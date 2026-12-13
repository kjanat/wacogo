//go:build !linux

package streams

import (
	"context"
	"os"
)

func readFile(_ context.Context, f *os.File, b []byte) (int, error) { return f.Read(b) }
