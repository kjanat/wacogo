package streams

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestShutdownInheritedPipe(t *testing.T) {
	var fd [2]int
	if err := unix.Pipe(fd[:]); err != nil {
		t.Fatal(err)
	}
	r, w := os.NewFile(uintptr(fd[0]), "stdin"), os.NewFile(uintptr(fd[1]), "writer")
	defer w.Close()
	s := NewIOReaderInputStream(nil, nil, r)
	if _, err := w.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	ctx := t.Context()
	if n, err := s.ReadContext(ctx, b[:]); n != 1 || err != nil || b[0] != 'x' {
		t.Fatalf("read %d %q %v", n, b, err)
	}
	done := make(chan error, 1)
	go func() { done <- s.DestroyOrphan(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown blocked while writer remained open")
	}
}

func TestReadFileHonorsDeadline(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if err := r.SetReadDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := readFile(ctx, r, make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
}
