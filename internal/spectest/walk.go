package spectest

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// WastFile names one upstream .wast file inside the mirror.
type WastFile struct {
	// Rel is the slash-separated path relative to the spec-mirror root
	// (e.g. "wasm-tools/alias.wast"). Stable across machines.
	Rel string
	// Abs is the absolute path on disk.
	Abs string
}

const (
	SyncStagePrefix  = ".syncspec-new-"
	SyncBackupPrefix = ".syncspec-old-"
)

// IsSyncWorkspace reports names reserved for staging and mirror recovery.
func IsSyncWorkspace(name string) bool {
	return name == ".syncspec-lock" || strings.HasPrefix(name, SyncStagePrefix) || strings.HasPrefix(name, SyncBackupPrefix)
}

// ListWast lists all .wast files in the given subdirectories of the spec
// mirror, returned in deterministic order.
//
// specRoot is the path to testdata/spec (typically reached via "../../testdata/spec"
// from a test file). subdirs are slash-separated mirror-relative subdirectories
// like "wasm-tools" or "wasmtime"; pass nil to walk everything.
func ListWast(specRoot string, subdirs []string) ([]WastFile, error) {
	if len(subdirs) == 0 {
		subdirs = []string{"."}
	}
	var out []WastFile
	for _, sub := range subdirs {
		top, _, _ := strings.Cut(filepath.ToSlash(filepath.Clean(sub)), "/")
		if IsSyncWorkspace(top) {
			continue
		}
		base := filepath.Join(specRoot, sub)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && filepath.Dir(path) == filepath.Clean(specRoot) && IsSyncWorkspace(d.Name()) {
				return fs.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".wast") {
				return nil
			}
			rel, err := filepath.Rel(specRoot, path)
			if err != nil {
				return err
			}
			out = append(out, WastFile{
				Rel: filepath.ToSlash(rel),
				Abs: path,
			})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("walk %s: %w", base, err)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out, nil
}

// LockMirror coordinates publication and regeneration. A process killed
// during publication leaves the directory in place for manual recovery.
func LockMirror(dir string) (func() error, error) {
	path := filepath.Join(dir, ".syncspec-lock")
	if err := os.Mkdir(path, 0o700); err != nil {
		return nil, fmt.Errorf("lock mirror (see tools/syncspec/README.md for recovery): %w", err)
	}
	return func() error { return os.Remove(path) }, nil
}
