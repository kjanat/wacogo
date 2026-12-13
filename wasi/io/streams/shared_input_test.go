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

// A pending Preview 3 read must not let other consumers skip ahead or
// report EOF. Committing only part of its buffer releases the rest.
func TestSharedInputReadReservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewIOReaderInputStream(nil, nil, bytes.NewReader([]byte("abcd")))
		defer s.DestroyOrphan(t.Context())
		synctest.Wait()
		ctx, finish := s.BeginRead(t.Context())
		buf := make([]byte, 3)
		if n, err := s.ReadContext(ctx, buf); n != 3 || err != nil || string(buf) != "abc" {
			t.Fatalf("reserve = %d, %v, %q", n, err, buf)
		}
		if result, err := s.Read(t.Context(), 4); err != nil {
			t.Fatal(err)
		} else if ok, present := result.(ResultListU8StreamErrorOk); !present || len(ok.Value) != 0 {
			t.Fatalf("read moved past the reservation: %#v", result)
		}
		poll := inputPollable{stream: s}
		a, b := poll.Done(), poll.Done()
		select {
		case <-a:
			t.Fatal("reserved bytes made input ready")
		case <-b:
			t.Fatal("reserved bytes made input ready")
		default:
		}
		finish(1)
		<-a
		<-b
		if result, err := s.Read(t.Context(), 4); err != nil {
			t.Fatal(err)
		} else if ok, present := result.(ResultListU8StreamErrorOk); !present || string(ok.Value) != "bcd" {
			t.Fatalf("partial commit read: %#v", result)
		}
	})
}

func TestSharedInputCancelledBeforeReservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newBlockingReader(bytes.NewReader([]byte("abc")))
		s := NewIOReaderInputStream(nil, nil, source)
		defer s.DestroyOrphan(t.Context())
		ctx, cancel := context.WithCancel(t.Context())
		ctx, finish := s.BeginRead(ctx)
		result := make(chan error, 1)
		go func() {
			_, err := s.ReadContext(ctx, make([]byte, 2))
			result <- err
		}()
		synctest.Wait()
		cancel()
		finish(0)
		source.Release()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled read = %v", err)
		}
		res, err := s.BlockingRead(t.Context(), 3)
		if ok, present := res.(ResultListU8StreamErrorOk); err != nil || !present || string(ok.Value) != "abc" {
			t.Fatalf("read after cancellation = %#v, %v", res, err)
		}
	})
}
