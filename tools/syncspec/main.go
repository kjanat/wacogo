// syncspec downloads the WebAssembly/component-model `test/` tree at the
// commit pinned in testdata/spec/UPSTREAM.txt and replaces the contents of
// testdata/spec/ with that tree. Intended to be run from the repo root.
package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kjanat/wacogo/internal/spectest"
)

func main() {
	specDir := flag.String("spec-dir", "testdata/spec", "directory holding UPSTREAM.txt and the mirror")
	flag.Parse()

	if err := run(*specDir); err != nil {
		fmt.Fprintf(os.Stderr, "syncspec: %v\n", err)
		os.Exit(1)
	}
}

func checkedPin(dir string) (pin string, err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer closeInto(&err, root)
	if err := checkMetadata(root); err != nil {
		return "", err
	}
	return readCommit(filepath.Join(dir, "UPSTREAM.txt"))
}

func run(specDir string) (err error) {
	commit, err := checkedPin(specDir)
	if err != nil {
		return fmt.Errorf("read UPSTREAM.txt: %w", err)
	}

	url := fmt.Sprintf("https://codeload.github.com/WebAssembly/component-model/tar.gz/%s", commit)
	fmt.Fprintf(os.Stderr, "fetching %s\n", url)

	resp, err := http.Get(url)
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	defer closeInto(&err, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: HTTP %d", resp.StatusCode)
	}

	count, err := install(resp.Body, commit, specDir, true)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %d .wast files into %s\n", count, specDir)
	return nil
}

func closeInto(err *error, c io.Closer) {
	*err = errors.Join(*err, c.Close())
}

var metadataFiles = []string{"UPSTREAM.txt", "skip.json"}

func extract(archive io.Reader, commit, specDir string) (count int, err error) {
	return install(archive, commit, specDir, false)
}

func install(archive io.Reader, commit, specDir string, recheck bool) (count int, err error) {
	root, err := os.OpenRoot(specDir)
	if err != nil {
		return 0, fmt.Errorf("open mirror: %w", err)
	}
	defer closeInto(&err, root)
	if err := checkMetadata(root); err != nil {
		return 0, err
	}

	stagePath, err := os.MkdirTemp(specDir, spectest.SyncStagePrefix)
	if err != nil {
		return 0, fmt.Errorf("create staging directory: %w", err)
	}
	stageName := filepath.Base(stagePath)
	defer func() { err = errors.Join(err, root.RemoveAll(stageName)) }()

	gz, err := gzip.NewReader(archive)
	if err != nil {
		return 0, fmt.Errorf("gunzip: %w", err)
	}
	defer closeInto(&err, gz)

	count, err = stageArchive(root, stageName, gz, commit)
	if err != nil {
		return 0, err
	}

	if count == 0 {
		return 0, fmt.Errorf("no fixtures under component-model-%s/test/", commit)
	}
	backupPath, err := os.MkdirTemp(specDir, spectest.SyncBackupPrefix)
	if err != nil {
		return 0, fmt.Errorf("create backup directory: %w", err)
	}
	backupName := filepath.Base(backupPath)
	unlock, lockErr := spectest.LockMirror(specDir)
	if lockErr != nil {
		return 0, errors.Join(lockErr, root.Remove(backupName))
	}
	defer func() { err = errors.Join(err, unlock()) }()
	if recheck {
		pin, e := checkedPin(specDir)
		if e != nil || pin != commit {
			return 0, errors.Join(fmt.Errorf("UPSTREAM.txt changed during sync of %s", commit), e, root.Remove(backupName))
		}
	}
	if err := replaceMirror(root, stageName, backupName, root.Rename); err != nil {
		return 0, errors.Join(err, root.Remove(backupName))
	}
	if err := root.RemoveAll(backupName); err != nil {
		fmt.Fprintf(os.Stderr, "syncspec: warning: installed mirror, but could not remove backup %s: %v\n", backupPath, err)
	}
	return count, nil
}

func checkMetadata(root *os.Root) error {
	for _, name := range metadataFiles {
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("check %s: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", name)
		}
	}
	return nil
}

func stageArchive(root *os.Root, stageName string, gz io.Reader, commit string) (count int, err error) {
	stage, err := root.OpenRoot(stageName)
	if err != nil {
		return 0, fmt.Errorf("open staging directory: %w", err)
	}
	defer closeInto(&err, stage)

	tr := tar.NewReader(gz)
	prefix := fmt.Sprintf("component-model-%s/test/", commit)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, fmt.Errorf("tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		rel, ok := strings.CutPrefix(hdr.Name, prefix)
		if !ok || !strings.HasSuffix(rel, ".wast") {
			continue
		}
		top, _, _ := strings.Cut(rel, "/")
		if slices.Contains(metadataFiles, top) {
			return 0, fmt.Errorf("spec path %q is inside mirror metadata", rel)
		}
		if spectest.IsSyncWorkspace(top) {
			return 0, fmt.Errorf("spec path %q is inside a reserved sync workspace", rel)
		}
		if err := writeFile(stage, rel, tr); err != nil {
			return 0, err
		}
		count++
	}
	// The gzip reader verifies the checksum and length only once it reaches the end of the stream.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return 0, fmt.Errorf("gunzip: %w", err)
	}
	return count, nil
}

func replaceMirror(root *os.Root, stageName, backupName string, rename func(oldName, newName string) error) error {
	previous, err := mirrorEntries(root, ".", slices.Concat(metadataFiles, []string{stageName, backupName})...)
	if err != nil {
		return fmt.Errorf("list mirror: %w", err)
	}
	staged, err := mirrorEntries(root, stageName)
	if err != nil {
		return fmt.Errorf("list staging directory: %w", err)
	}

	var setAside, placed []string
	rollback := func(cause error) error {
		errs := []error{cause}
		for _, name := range placed {
			errs = append(errs, rename(name, filepath.Join(stageName, name)))
		}
		for _, name := range setAside {
			errs = append(errs, rename(filepath.Join(backupName, name), name))
		}
		return errors.Join(errs...)
	}
	for _, name := range previous {
		if err := rename(name, filepath.Join(backupName, name)); err != nil {
			return rollback(fmt.Errorf("set aside %s: %w", name, err))
		}
		setAside = append(setAside, name)
	}
	for _, name := range staged {
		if err := rename(filepath.Join(stageName, name), name); err != nil {
			return rollback(fmt.Errorf("place %s: %w", name, err))
		}
		placed = append(placed, name)
	}
	return nil
}

func mirrorEntries(root *os.Root, dir string, exclude ...string) ([]string, error) {
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if slices.Contains(exclude, e.Name()) || (dir == "." && spectest.IsSyncWorkspace(e.Name())) {
			continue
		}
		names = append(names, e.Name())
	}
	return names, nil
}

func writeFile(root *os.Root, name string, r io.Reader) (err error) {
	// Tar names use slashes. Apply the same separator and drive rules on all hosts.
	dst, err := filepath.Localize(name)
	if err != nil || strings.ContainsAny(name, `\:`) {
		return fmt.Errorf("invalid spec path %q", name)
	}
	if err := root.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(dst), err)
	}
	f, err := root.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return fmt.Errorf("create %s: %w", dst, err)
	}
	defer closeInto(&err, f)
	if _, err := io.Copy(f, r); err != nil {
		return fmt.Errorf("write %s: %w", dst, err)
	}
	return nil
}

func readCommit(path string) (commit string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer closeInto(&err, f)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "commit" {
			return strings.TrimSpace(v), nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("no commit: line in %s", path)
}
