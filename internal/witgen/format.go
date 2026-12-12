package witgen

import "fmt"

// Format selects how Generate formats the files it emits.
type Format int

const (
	// FormatGofmt formats output with gofmt.
	FormatGofmt Format = iota
	// FormatGofumpt formats output with gofumpt and all of its extra rules.
	// OutDir must lie inside a Go module: the language version and module
	// path come from its go.mod.
	FormatGofumpt
)

// String returns the flag value that selects f.
func (f Format) String() string {
	switch f {
	case FormatGofmt:
		return "gofmt"
	case FormatGofumpt:
		return "gofumpt"
	default:
		return fmt.Sprintf("Format(%d)", int(f))
	}
}

// Set parses "gofmt" or "gofumpt" into f.
func (f *Format) Set(s string) error {
	switch s {
	case "gofmt":
		*f = FormatGofmt
	case "gofumpt":
		*f = FormatGofumpt
	default:
		return fmt.Errorf("unknown format %q, want gofmt or gofumpt", s)
	}
	return nil
}

type formatFunc func(filename string, src []byte) ([]byte, error)

// outputFormatter returns the final formatting pass for f. Emitted files are
// already gofmt-clean, so FormatGofmt returns them unchanged.
func outputFormatter(f Format, outDir string) (formatFunc, error) {
	switch f {
	case FormatGofmt:
		return func(_ string, src []byte) ([]byte, error) { return src, nil }, nil
	case FormatGofumpt:
		mod, err := findOutputModule(outDir)
		if err != nil {
			return nil, err
		}
		return mod.gofumpt, nil
	default:
		return nil, fmt.Errorf("witgen: unknown format %v", f)
	}
}
