package streams

import (
	"compress/gzip"
	"context"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"testing/synctest"
)

func TestCloseInterruptsBlockedIO(t *testing.T) {
	osReader, osWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer osReader.Close()
	defer osWriter.Close()
	pipeReader, pipeWriter := io.Pipe()
	netClient, netServer := net.Pipe()
	defer netClient.Close()
	defer netServer.Close()
	for name, tc := range map[string]struct {
		closer io.Closer
		want   bool
	}{
		"*os.File":         {osReader, true},
		"*io.PipeReader":   {pipeReader, true},
		"*io.PipeWriter":   {pipeWriter, true},
		"net.Conn":         {netClient, true},
		"*gzip.Writer":     {gzip.NewWriter(io.Discard), false},
		"custom io.Closer": {&closingReader{}, false},
	} {
		if got := closeInterruptsBlockedIO(tc.closer); got != tc.want {
			t.Errorf("%s: closeInterruptsBlockedIO = %v, want %v", name, got, tc.want)
		}
	}
}

type overlapDetectingCloser struct {
	release chan struct{}
	mu      sync.Mutex
	inIO    bool
	closes  int
	overlap bool
}

func newOverlapDetectingCloser() *overlapDetectingCloser {
	return &overlapDetectingCloser{release: make(chan struct{})}
}

func (c *overlapDetectingCloser) block() {
	c.mu.Lock()
	c.inIO = true
	c.mu.Unlock()
	<-c.release
	c.mu.Lock()
	c.inIO = false
	c.mu.Unlock()
}

func (c *overlapDetectingCloser) Read(_ []byte) (int, error) {
	c.block()
	return 0, io.EOF
}

func (c *overlapDetectingCloser) Write(p []byte) (int, error) {
	c.block()
	return len(p), nil
}

func (c *overlapDetectingCloser) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closes++
	c.overlap = c.overlap || c.inIO
	return nil
}

func (c *overlapDetectingCloser) state() (closes int, overlap bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closes, c.overlap
}

func dropWaitsForWorkerBeforeClose(t *testing.T, underlying *overlapDetectingCloser, drop func(context.Context) error) {
	t.Helper()
	synctest.Wait()
	dropped := make(chan error, 1)
	go func() { dropped <- drop(context.Background()) }()
	synctest.Wait()
	if closes, _ := underlying.state(); closes != 0 {
		t.Errorf("Close calls while the worker is blocked = %d, want 0", closes)
	}
	close(underlying.release)
	if err := <-dropped; err != nil {
		t.Fatalf("Drop: %v", err)
	}
	if closes, overlap := underlying.state(); closes != 1 || overlap {
		t.Fatalf("Close calls = %d, overlapped I/O = %v, want 1 and false", closes, overlap)
	}
}

func TestReaderDropClosesOtherReadersAfterThePumperStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := newOverlapDetectingCloser()
		s := NewIOReaderInputStream(nil, nil, reader)
		dropWaitsForWorkerBeforeClose(t, reader, s.Drop)
	})
}

func TestDropClosesOtherWritersAfterTheDrainerStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		writer := newOverlapDetectingCloser()
		s := NewIOWriterOutputStream(nil, nil, writer)
		okWrite(t, s, []byte("x"))
		dropWaitsForWorkerBeforeClose(t, writer, s.Drop)
	})
}
