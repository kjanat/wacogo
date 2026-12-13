package async

import (
	"bytes"
	"io"
	"testing"
)

type finalByteReader struct {
	err   error
	reads int
}

func (r *finalByteReader) Read(p []byte) (int, error) {
	r.reads++
	if r.reads > 1 {
		return 0, io.EOF
	}
	p[0] = 'x'
	return 1, r.err
}

func TestReadableFinalByte(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		closeEarly bool
		move       bool
		status     byte
	}{
		{"read-error", io.ErrUnexpectedEOF, false, false, 1},
		{"close-after-byte", io.ErrUnexpectedEOF, true, false, 1},
		{"move-after-byte", io.ErrUnexpectedEOF, false, true, 1},
		{"clean-eof", io.EOF, false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s Scheduler
			defer s.Close()
			input := &finalByteReader{err: tc.err}
			id, completion, err := s.ReadViaStream(input)
			if err != nil {
				t.Fatal(err)
			}
			stream, err := s.TakeReadable(id, TypeID(false, "u8"))
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			future, err := s.TakeReadable(completion, TypeID(true, "result<_,enum<io,illegal-byte-sequence,pipe>>"))
			if err != nil {
				t.Fatal(err)
			}
			defer future.Close()
			ctx := t.Context()
			if b, err := stream.Read(ctx, nil); err != nil || b != byte('x') {
				t.Fatalf("first read = %v, %v", b, err)
			}
			if tc.closeEarly {
				if err := stream.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if tc.move {
				var dst Scheduler
				defer dst.Close()
				typ := TypeID(false, "u8")
				moved, err := stream.Move(&dst, typ)
				if err != nil {
					t.Fatal(err)
				}
				stream, err = dst.TakeReadable(moved, typ)
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close()
			}
			// A consumer may await completion before asking for another byte.
			value, err := future.Read(ctx, nil)
			status, ok := value.([]byte)
			if err != nil || !ok || !bytes.Equal(status, []byte{tc.status, 0}) {
				t.Errorf("completion = %v, %v, want [%d 0]", value, err, tc.status)
			}
			if !tc.closeEarly {
				if b, err := stream.Read(ctx, nil); b != nil || err != tc.err {
					t.Errorf("second read = %v, %v, want nil, %v", b, err, tc.err)
				}
				if b, err := stream.Read(ctx, nil); b != nil || err != io.EOF {
					t.Errorf("after terminal error = %v, %v", b, err)
				}
			}
			if input.reads != 1 {
				t.Errorf("host reads = %d, want 1", input.reads)
			}
		})
	}
}
