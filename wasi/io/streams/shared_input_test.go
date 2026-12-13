package streams

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"testing/synctest"
)

func TestSharedInputConcurrentReaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		input := make([]byte, 256)
		for i := range input {
			input[i] = byte(i)
		}
		source := newBlockingReader(bytes.NewReader(input))
		s := NewIOReaderInputStream(nil, nil, source, WithBufferSize(7))
		defer s.Drop(t.Context())
		data := make(chan []byte, len(input))
		var wg sync.WaitGroup
		// Two Preview 3 readers and one Preview 2 reader must share a
		// single cursor even if they all wake up for the same few bytes.
		for range 2 {
			wg.Go(func() {
				for {
					var buf [3]byte
					n, err := s.ReadContext(t.Context(), buf[:])
					if err != nil {
						if !errors.Is(err, io.EOF) {
							t.Error(err)
						}
						return
					}
					data <- buf[:n]
				}
			})
		}
		wg.Go(func() {
			for {
				res, err := s.BlockingRead(t.Context(), 5)
				if err != nil {
					t.Error(err)
					return
				}
				chunk, ok := res.(ResultListU8StreamErrorOk)
				if !ok {
					return
				}
				data <- chunk.Value
			}
		})
		synctest.Wait()
		source.Release()
		wg.Wait()
		close(data)
		var count [256]int
		for chunk := range data {
			for _, b := range chunk {
				count[b]++
			}
		}
		for b, n := range count {
			if n != 1 {
				t.Fatalf("read byte %d %d times", b, n)
			}
		}
	})
}

func TestSharedInputCancellationAndDrop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newBlockingReader(bytes.NewReader(nil))
		s := NewIOReaderInputStream(nil, nil, source)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		failed := make(chan error, 1)
		go func() {
			_, err := s.ReadContext(ctx, make([]byte, 1))
			failed <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-failed; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if len(s.subscriptions.subscriptions) != 0 {
			t.Fatal("canceled read left a subscription behind")
		}
		done := make(chan ResultListU8StreamError, 1)
		go func() {
			res, err := s.BlockingRead(t.Context(), 1)
			if err != nil {
				t.Error(err)
			}
			done <- res
		}()
		synctest.Wait()
		// This io.Reader cannot be interrupted. Guest consumers must wake
		// immediately even while teardown waits for the underlying read.
		dropped := make(chan error, 1)
		go func() { dropped <- s.DestroyOrphan(t.Context()) }()
		if _, ok := (<-done).(ResultListU8StreamErrorErr); !ok {
			t.Fatal("stream destruction did not close the reader")
		}
		source.Release()
		if err := <-dropped; err != nil {
			t.Fatal(err)
		}
	})
}
