package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/kjanat/wacogo/internal/spectest"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReadCommit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "UPSTREAM.txt")
	writeTestFile(t, path, "repo: x\ncommit:  abc123 \n")
	if got, err := readCommit(path); err != nil || got != "abc123" {
		t.Fatalf("readCommit = %q, %v", got, err)
	}
	writeTestFile(t, path, "repo: x\n")
	if _, err := readCommit(path); err == nil || !strings.Contains(err.Error(), "no commit") {
		t.Fatalf("readCommit without commit = %v", err)
	}
	if _, err := readCommit(filepath.Join(dir, "missing")); !os.IsNotExist(err) {
		t.Fatalf("readCommit missing = %v", err)
	}
}

type archiveTransport struct {
	status  int
	archive []byte
	url     string
}

func (a *archiveTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	a.url = req.URL.String()
	return &http.Response{StatusCode: a.status, Body: io.NopCloser(bytes.NewReader(a.archive)), Request: req}, nil
}

func TestRunDownloadsPinnedCommit(t *testing.T) {
	saved := http.DefaultClient.Transport
	t.Cleanup(func() { http.DefaultClient.Transport = saved })

	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "UPSTREAM.txt"), "commit: c1\n")
	transport := &archiveTransport{status: http.StatusOK, archive: testArchive(t)}
	http.DefaultClient.Transport = transport
	if err := run(dir); err != nil {
		t.Fatal(err)
	}
	if want := "https://codeload.github.com/WebAssembly/component-model/tar.gz/c1"; transport.url != want {
		t.Fatalf("url = %q, want %q", transport.url, want)
	}
	if got := readTestFile(t, filepath.Join(dir, "two.wast")); got != "two" {
		t.Fatalf("two.wast = %q", got)
	}

	transport.status = http.StatusNotFound
	if err := run(dir); err == nil || err.Error() != "download: HTTP 404" {
		t.Fatalf("run with 404 = %v", err)
	}
	if err := run(filepath.Join(dir, "missing")); err == nil || !strings.HasPrefix(err.Error(), "read UPSTREAM.txt:") {
		t.Fatalf("run without UPSTREAM.txt = %v", err)
	}
}

type testEntry struct{ name, body string }

func testArchive(t *testing.T, extra ...testEntry) []byte {
	t.Helper()
	return gzipBytes(t, tarBytes(t, extra...))
}

func tarBytes(t *testing.T, extra ...testEntry) []byte {
	t.Helper()
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	entries := []testEntry{
		{"component-model-c1/test/a/one.wast", "one"},
		{"component-model-c1/test/two.wast", "two"},
		{"component-model-c1/test/notes.md", "skip"},
		{"component-model-c1/design/x.wast", "skip"},
	}
	for _, entry := range append(entries, extra...) {
		name, body := entry.name, entry.body
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.WriteHeader(&tar.Header{Name: "component-model-c1/test/dir.wast/", Mode: 0o755, Typeflag: tar.TypeDir}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	if _, err := gz.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

func seedMirror(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "UPSTREAM.txt"), "commit: c1\n")
	writeTestFile(t, filepath.Join(dir, "skip.json"), "{}")
	writeTestFile(t, filepath.Join(dir, "old", "stale.wast"), "stale")
	return dir
}

func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			files[filepath.ToSlash(rel)] = "-> " + target
			return err
		case d.IsDir():
			files[filepath.ToSlash(rel)+"/"] = ""
			return nil
		default:
			data, err := os.ReadFile(path)
			files[filepath.ToSlash(rel)] = string(data)
			return err
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func assertUnchanged(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	if got := snapshot(t, dir); !maps.Equal(got, want) {
		t.Fatalf("mirror changed:\n got %v\nwant %v", got, want)
	}
}

func TestExtractReplacesMirror(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "UPSTREAM.txt"), "commit: c1\n")
	writeTestFile(t, filepath.Join(dir, "skip.json"), "{}")
	writeTestFile(t, filepath.Join(dir, "old", "stale.wast"), "stale")

	count, err := extract(bytes.NewReader(testArchive(t)), "c1", dir)
	if err != nil || count != 2 {
		t.Fatalf("extract = %d, %v", count, err)
	}
	if got := readTestFile(t, filepath.Join(dir, "a", "one.wast")); got != "one" {
		t.Fatalf("one.wast = %q", got)
	}
	if got := readTestFile(t, filepath.Join(dir, "two.wast")); got != "two" {
		t.Fatalf("two.wast = %q", got)
	}
	if got := readTestFile(t, filepath.Join(dir, "skip.json")); got != "{}" {
		t.Fatalf("skip.json = %q", got)
	}
	if got := readTestFile(t, filepath.Join(dir, "UPSTREAM.txt")); got != "commit: c1\n" {
		t.Fatalf("UPSTREAM.txt = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "old")); !os.IsNotExist(err) {
		t.Fatalf("stale mirror entry kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.md")); !os.IsNotExist(err) {
		t.Fatalf("non-wast file written: %v", err)
	}
}

func TestExtractPreservesRecoveryOutsideFixtureDiscovery(t *testing.T) {
	dir := seedMirror(t)
	recovery := filepath.Join(dir, ".syncspec-old-retained", "old", "stale.wast")
	writeTestFile(t, recovery, "backup")
	if _, err := extract(bytes.NewReader(testArchive(t)), "c1", dir); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, recovery); got != "backup" {
		t.Fatalf("recovery contents = %q", got)
	}
	for _, subdirs := range [][]string{nil, {".syncspec-old-retained", ".syncspec-old-retained/old", "a"}} {
		files, err := spectest.ListWast(dir, subdirs)
		want := 1
		if subdirs == nil {
			want = 2
		}
		if err != nil || len(files) != want || files[0].Rel != "a/one.wast" || want == 2 && files[1].Rel != "two.wast" {
			t.Fatalf("ListWast(%v) = %v, %v", subdirs, files, err)
		}
	}
}

func TestExtractFailureKeepsMirror(t *testing.T) {
	truncated := tarBytes(t, testEntry{"component-model-c1/test/z.wast", strings.Repeat("z", 4096)})
	truncated = truncated[:len(truncated)-2048]
	for _, tc := range []struct {
		name    string
		archive []byte
		check   func(error) bool
	}{
		{"late duplicate", testArchive(t, testEntry{"component-model-c1/test/a/one.wast", "replacement"}), func(err error) bool {
			return errors.Is(err, os.ErrExist)
		}},
		{"truncated member", gzipBytes(t, truncated), func(err error) bool {
			return err != nil && strings.HasPrefix(err.Error(), "write z.wast:")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := seedMirror(t)
			before := snapshot(t, dir)
			count, err := extract(bytes.NewReader(tc.archive), "c1", dir)
			if !tc.check(err) || count != 0 {
				t.Fatalf("extract = %d, %v", count, err)
			}
			assertUnchanged(t, dir, before)
		})
	}
}

func TestExtractRejectsCorruptGzip(t *testing.T) {
	corrupt := testArchive(t)
	corrupt[len(corrupt)-8] ^= 0xff
	valid := testArchive(t)
	for name, archive := range map[string][]byte{
		"checksum":          corrupt,
		"truncated trailer": valid[:len(valid)-4],
	} {
		t.Run(name, func(t *testing.T) {
			dir := seedMirror(t)
			before := snapshot(t, dir)
			if count, err := extract(bytes.NewReader(archive), "c1", dir); err == nil || !strings.HasPrefix(err.Error(), "gunzip:") || count != 0 {
				t.Fatalf("extract = %d, %v", count, err)
			}
			assertUnchanged(t, dir, before)
		})
	}
}

func TestExtractRejectsMaliciousPaths(t *testing.T) {
	for _, rel := range []string{"../escape.wast", "a/../../escape.wast", "/abs.wast", `a\escape.wast`, "C:escape.wast"} {
		t.Run(rel, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "spec")
			writeTestFile(t, filepath.Join(dir, "UPSTREAM.txt"), "commit: c1\n")
			before := snapshot(t, parent)
			archive := testArchive(t, testEntry{"component-model-c1/test/" + rel, "x"})
			if _, err := extract(bytes.NewReader(archive), "c1", dir); err == nil || !strings.HasPrefix(err.Error(), "invalid spec path") {
				t.Fatalf("extract = %v", err)
			}
			assertUnchanged(t, parent, before)
		})
	}
}

func TestExtractRemovesDirectoryLinkOnly(t *testing.T) {
	dir, outside := seedMirror(t), t.TempDir()
	writeTestFile(t, filepath.Join(outside, "sentinel"), "keep")
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Skipf("cannot create directory symlink: %v", err)
	}
	if count, err := extract(bytes.NewReader(testArchive(t)), "c1", dir); err != nil || count != 2 {
		t.Fatalf("extract = %d, %v", count, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "linked")); !os.IsNotExist(err) {
		t.Fatalf("link kept: %v", err)
	}
	if got := readTestFile(t, filepath.Join(outside, "sentinel")); got != "keep" {
		t.Fatalf("sentinel = %q", got)
	}
	if got := readTestFile(t, filepath.Join(dir, "skip.json")); got != "{}" {
		t.Fatalf("skip.json = %q", got)
	}
	if got := readTestFile(t, filepath.Join(dir, "UPSTREAM.txt")); got != "commit: c1\n" {
		t.Fatalf("UPSTREAM.txt = %q", got)
	}
}

func TestExtractRejectsIrregularMetadata(t *testing.T) {
	t.Run("directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "skip.json"), 0o755); err != nil {
			t.Fatal(err)
		}
		before := snapshot(t, dir)
		if _, err := extract(bytes.NewReader(testArchive(t)), "c1", dir); err == nil || err.Error() != "skip.json is not a regular file" {
			t.Fatalf("extract = %v", err)
		}
		assertUnchanged(t, dir, before)
	})
	t.Run("link", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "real.txt"), "commit: c1\n")
		if err := os.Symlink("real.txt", filepath.Join(dir, "UPSTREAM.txt")); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		before := snapshot(t, dir)
		if _, err := extract(bytes.NewReader(testArchive(t)), "c1", dir); err == nil || err.Error() != "UPSTREAM.txt is not a regular file" {
			t.Fatalf("extract = %v", err)
		}
		assertUnchanged(t, dir, before)
	})
}

func TestExtractRejectsMetadataDescendants(t *testing.T) {
	for _, rel := range []string{"skip.json/injected.wast", "UPSTREAM.txt/injected.wast"} {
		t.Run(rel, func(t *testing.T) {
			dir := seedMirror(t)
			before := snapshot(t, dir)
			archive := testArchive(t, testEntry{"component-model-c1/test/" + rel, "x"})
			want := fmt.Sprintf("spec path %q is inside mirror metadata", rel)
			if _, err := extract(bytes.NewReader(archive), "c1", dir); err == nil || err.Error() != want {
				t.Fatalf("extract = %v, want %s", err, want)
			}
			assertUnchanged(t, dir, before)
		})
	}
}

func TestExtractRestoresMirrorWhenSetAsideFails(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() == 0 {
		t.Skip("needs Linux, where moving a directory to another parent needs write permission on it")
	}
	dir := seedMirror(t)
	writeTestFile(t, filepath.Join(dir, "a-first", "kept.wast"), "kept")
	locked := filepath.Join(dir, "old")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	before := snapshot(t, dir)
	_, err := extract(bytes.NewReader(testArchive(t)), "c1", dir)
	if err == nil || !strings.HasPrefix(err.Error(), "set aside old:") {
		t.Fatalf("extract = %v", err)
	}
	assertUnchanged(t, dir, before)
}

type hookReader struct {
	r           io.Reader
	first, done func()
}

func (h *hookReader) Read(p []byte) (int, error) {
	if h.first != nil {
		h.first()
		h.first = nil
	}
	n, err := h.r.Read(p)
	if err == io.EOF && h.done != nil {
		h.done()
		h.done = nil
	}
	return n, err
}

func chmodTest(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func stagingDir(t *testing.T, dir string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, ".syncspec-new-*"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("staging directories = %v, %v", matches, err)
	}
	return matches[0]
}

func TestExtractReportsFilesystemFailures(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX directory permissions")
	}
	for _, tc := range []struct {
		name   string
		before func(t *testing.T, dir string)
		first  func(t *testing.T, dir string)
		done   func(t *testing.T, dir string)
		want   string
	}{
		{
			name: "unsearchable mirror", want: "check UPSTREAM.txt:",
			before: func(t *testing.T, dir string) { chmodTest(t, dir, 0o444) },
		},
		{
			name: "read-only mirror", want: "create staging directory:",
			before: func(t *testing.T, dir string) { chmodTest(t, dir, 0o555) },
		},
		{
			name: "unopenable staging directory", want: "open staging directory:",
			first: func(t *testing.T, dir string) { chmodTest(t, stagingDir(t, dir), 0o000) },
		},
		{
			name: "mirror turns read-only", want: "create backup directory:",
			done: func(t *testing.T, dir string) { chmodTest(t, dir, 0o555) },
		},
		{
			name: "mirror turns unreadable", want: "list mirror:",
			done: func(t *testing.T, dir string) { chmodTest(t, dir, 0o333) },
		},
		{
			name: "staging directory turns unreadable", want: "list staging directory:",
			done: func(t *testing.T, dir string) { chmodTest(t, stagingDir(t, dir), 0o333) },
		},
		{
			name: "previous mirror cannot be removed",
			before: func(t *testing.T, dir string) {
				writeTestFile(t, filepath.Join(dir, "old", "locked", "stale.wast"), "stale")
				chmodTest(t, filepath.Join(dir, "old", "locked"), 0o555)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := seedMirror(t)
			t.Cleanup(func() {
				filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
					if d != nil && d.IsDir() {
						os.Chmod(path, 0o755)
					}
					return nil
				})
				os.Chmod(dir, 0o755)
			})
			archive := &hookReader{r: bytes.NewReader(testArchive(t))}
			if tc.before != nil {
				tc.before(t, dir)
			}
			if tc.first != nil {
				archive.first = func() { tc.first(t, dir) }
			}
			if tc.done != nil {
				archive.done = func() { tc.done(t, dir) }
			}
			count, err := extract(archive, "c1", dir)
			if tc.want == "" {
				if err != nil || count != 2 {
					t.Fatalf("extract = %d, %v, want committed mirror", count, err)
				}
				if got := readTestFile(t, filepath.Join(dir, "a", "one.wast")); got != "one" {
					t.Fatalf("installed mirror contents = %q", got)
				}
				recovery, err := filepath.Glob(filepath.Join(dir, ".syncspec-old-*", "old", "locked", "stale.wast"))
				if err != nil || len(recovery) != 1 {
					t.Fatalf("retained recovery files = %v, %v", recovery, err)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) || count != 0 {
				t.Fatalf("extract = %d, %v, want prefix %q", count, err, tc.want)
			}
		})
	}
}

func TestReplaceMirrorRollsBack(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failAt int
		want   string
	}{
		{"set aside", 2, "set aside old: boom"},
		{"place", 4, "place two.wast: boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := seedMirror(t)
			writeTestFile(t, filepath.Join(dir, "a-first", "kept.wast"), "kept")
			writeTestFile(t, filepath.Join(dir, "stage", "a", "one.wast"), "one")
			writeTestFile(t, filepath.Join(dir, "stage", "two.wast"), "two")
			if err := os.Mkdir(filepath.Join(dir, "backup"), 0o755); err != nil {
				t.Fatal(err)
			}
			before := snapshot(t, dir)
			root := openTestRoot(t, dir)
			calls := 0
			rename := func(oldName, newName string) error {
				calls++
				if calls == tc.failAt {
					return errors.New("boom")
				}
				return root.Rename(oldName, newName)
			}
			if err := replaceMirror(root, "stage", "backup", rename); err == nil || err.Error() != tc.want {
				t.Fatalf("replaceMirror = %v, want %s", err, tc.want)
			}
			assertUnchanged(t, dir, before)
		})
	}
}

func TestReplaceMirrorReportsFailedRollback(t *testing.T) {
	dir := seedMirror(t)
	writeTestFile(t, filepath.Join(dir, "stage", "two.wast"), "two")
	if err := os.Mkdir(filepath.Join(dir, "backup"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := openTestRoot(t, dir)
	calls := 0
	rename := func(oldName, newName string) error {
		calls++
		if calls == 1 {
			return root.Rename(oldName, newName)
		}
		return fmt.Errorf("rename %s: boom", oldName)
	}
	err := replaceMirror(root, "stage", "backup", rename)
	want := fmt.Sprintf("place two.wast: rename %s: boom\nrename %s: boom", filepath.Join("stage", "two.wast"), filepath.Join("backup", "old"))
	if err == nil || err.Error() != want {
		t.Fatalf("replaceMirror = %q", err)
	}
	if got := readTestFile(t, filepath.Join(dir, "backup", "old", "stale.wast")); got != "stale" {
		t.Fatalf("backup = %q", got)
	}
}

func TestExtractErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := extract(strings.NewReader("not gzip"), "c1", dir); err == nil || !strings.HasPrefix(err.Error(), "gunzip:") {
		t.Fatalf("extract non-gzip = %v", err)
	}

	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	if _, err := gz.Write([]byte("not a tar archive, but long enough to fill a header block ................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................")); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := extract(&archive, "c1", dir); err == nil || !strings.HasPrefix(err.Error(), "tar:") {
		t.Fatalf("extract non-tar = %v", err)
	}

	if _, err := extract(bytes.NewReader(testArchive(t)), "c1", filepath.Join(dir, "missing")); err == nil || !strings.HasPrefix(err.Error(), "open mirror:") {
		t.Fatalf("extract into missing dir = %v", err)
	}
}

func openTestRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func TestWriteFileRejectsInvalidNames(t *testing.T) {
	dir := t.TempDir()
	root := openTestRoot(t, dir)
	for _, name := range []string{"dir/../case.wast", "/case.wast", `dir\case.wast`, "C:case.wast"} {
		if err := writeFile(root, name, strings.NewReader("")); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("mirror after invalid names: %v, %v", entries, err)
	}
}

func TestWriteFileConfinesDirectoryLinks(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	root := openTestRoot(t, dir)
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Skipf("cannot create directory symlink: %v", err)
	}
	if err := writeFile(root, "linked/nested/case.wast", strings.NewReader("")); err == nil {
		t.Fatal("accepted a directory link outside the mirror")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("outside directory changed: %v, %v", entries, err)
	}
}

func TestWriteFileErrors(t *testing.T) {
	dir := t.TempDir()
	root := openTestRoot(t, dir)
	blocker := filepath.Join(dir, "file")
	writeTestFile(t, blocker, "x")
	if err := writeFile(root, "file/sub/a.wast", strings.NewReader("a")); err == nil || !strings.HasPrefix(err.Error(), "mkdir ") {
		t.Fatalf("writeFile under file = %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "a.wast"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(root, "a.wast", strings.NewReader("a")); err == nil || !strings.HasPrefix(err.Error(), "create ") {
		t.Fatalf("writeFile onto dir = %v", err)
	}
	if err := writeFile(root, "b.wast", iotest.ErrReader(os.ErrClosed)); err == nil || !strings.HasPrefix(err.Error(), "write ") {
		t.Fatalf("writeFile with failing reader = %v", err)
	}
}

func TestPublicationGuards(t *testing.T) {
	for _, mode := range []string{"wrong prefix", "busy", "pin changed", "bad metadata"} {
		t.Run(mode, func(t *testing.T) {
			dir := seedMirror(t)
			archive := testArchive(t)
			commit := "c1"
			switch mode {
			case "wrong prefix":
				commit = "other"
			case "busy":
				unlock, err := spectest.LockMirror(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := unlock(); err != nil {
						t.Error(err)
					}
				}()
			case "pin changed":
				writeTestFile(t, filepath.Join(dir, "UPSTREAM.txt"), "commit: c2\n")
			case "bad metadata":
				if err := os.Remove(filepath.Join(dir, "UPSTREAM.txt")); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(filepath.Join(dir, "UPSTREAM.txt"), 0o700); err != nil {
					t.Fatal(err)
				}
				if _, err := checkedPin(dir); err == nil || !strings.Contains(err.Error(), "regular file") {
					t.Fatal(err)
				}
			}
			before := snapshot(t, dir)
			n, err := install(bytes.NewReader(archive), commit, dir, true)
			if err == nil || n != 0 {
				t.Fatal(n, err)
			}
			if mode == "wrong prefix" && !strings.Contains(err.Error(), "component-model-other/test/") {
				t.Fatal(err)
			}
			assertUnchanged(t, dir, before)
		})
	}
}
