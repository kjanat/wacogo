package witgen

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/mod/modfile"
	gofumpt "mvdan.cc/gofumpt/format"
)

// outputModule is the Go module that receives the generated files.
type outputModule struct {
	Path        string
	LangVersion string
}

// findOutputModule reads the go.mod in outDir or its nearest parent.
func findOutputModule(outDir string) (outputModule, error) {
	start, err := filepath.Abs(outDir)
	if err != nil {
		return outputModule{}, fmt.Errorf("witgen: resolve %s: %w", outDir, err)
	}
	for dir := start; ; {
		gomod := filepath.Join(dir, "go.mod")
		data, err := os.ReadFile(gomod)
		switch {
		case err == nil:
			return parseOutputModule(gomod, data)
		case !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return outputModule{}, fmt.Errorf("witgen: read %s: %w", gomod, err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return outputModule{}, fmt.Errorf("witgen: gofumpt format needs a go.mod in %s or its parents", start)
		}
		dir = parent
	}
}

func parseOutputModule(gomod string, data []byte) (outputModule, error) {
	f, err := modfile.ParseLax(gomod, data, nil)
	if err != nil {
		return outputModule{}, fmt.Errorf("witgen: parse %s: %w", gomod, err)
	}
	if f.Module == nil {
		return outputModule{}, fmt.Errorf("witgen: %s has no module directive", gomod)
	}
	// cmd/go assumes go 1.16 for a go.mod without a go directive.
	goVersion := "1.16"
	if f.Go != nil {
		goVersion = f.Go.Version
	}
	return outputModule{Path: f.Module.Mod.Path, LangVersion: "go" + goVersion}, nil
}

// gofumpt formats src with every gofumpt extra rule for this module.
func (m outputModule) gofumpt(filename string, src []byte) ([]byte, error) {
	out, err := gofumpt.Source(src, gofumpt.Options{
		LangVersion: m.LangVersion,
		ModulePath:  m.Path,
		Extra:       gofumpt.Extra{GroupParams: true, ClotheReturns: true, BalanceCalls: true},
	})
	if err != nil {
		return nil, fmt.Errorf("witgen: gofumpt %s: %w", filename, err)
	}
	return out, nil
}
