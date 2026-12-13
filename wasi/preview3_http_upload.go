package wasi

import (
	"bytes"
	"errors"
	"io"
	"sync"
	"sync/atomic"
)

const (
	maxUploadBytes = 8 << 20
	maxStagedBytes = 32 << 20

	httpConnectionTerminated = 7
	httpRequestBodySize      = 17
	httpInvalidURI           = 19
	httpIncompleteResponse   = 25
	httpProtocolError        = 35
	httpInternalError        = 38
)

// Account for retained buffer capacity across the requests of one HTTP
// host instance. A forwarded host stream can write from an I/O worker.
type uploadBudget struct{ used atomic.Int64 }

type httpUpload struct {
	mu               sync.Mutex
	budget           *uploadBudget
	data             bytes.Buffer
	closed, overflow bool
	failure          byte
	transmit         func([]byte) error
}

func (u *httpUpload) Write(data []byte) (int, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed || u.overflow {
		return 0, io.ErrClosedPipe
	}
	if len(data) > maxUploadBytes-u.data.Len() {
		u.overflow = true
		return 0, errors.New("wasi:http: upload exceeds 8 MiB")
	}
	if len(data) > u.data.Available() {
		// Choose capacity explicitly so growth cannot exceed either limit.
		capacity := min(maxUploadBytes, max(64, u.data.Len()+len(data), 2*u.data.Cap()))
		delta := int64(capacity - u.data.Cap())
		if u.budget != nil && u.budget.used.Add(delta) > maxStagedBytes {
			u.budget.used.Add(-delta)
			u.overflow = true
			return 0, errors.New("wasi:http: staged uploads exceed 32 MiB")
		}
		buf := make([]byte, u.data.Len(), capacity)
		copy(buf, u.data.Bytes())
		u.data = *bytes.NewBuffer(buf)
	}
	return u.data.Write(data)
}

// Close only signals the end of the body. The caller still has to send it.
func (u *httpUpload) Close() error {
	u.mu.Lock()
	u.closed = true
	u.mu.Unlock()
	return nil
}

func (u *httpUpload) isClosed() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.closed
}

func (u *httpUpload) SetTransmission(resolve func([]byte) error) {
	u.transmit = resolve
}

// CloseWithError runs on the scheduler after a failed stream transfer.
func (u *httpUpload) CloseWithError(error) error {
	if u.overflow {
		return u.finish(httpRequestBodySize)
	}
	return u.finish(httpInternalError)
}

// finish runs on the scheduler when the request was sent, failed or dropped.
// Detach the callback before notifying a waiting guest and free the staging
// budget even if the guest dropped its transmission future.
func (u *httpUpload) finish(code byte) error {
	u.mu.Lock()
	u.closed = true
	if u.budget != nil {
		u.budget.used.Add(-int64(u.data.Cap()))
	}
	u.data = bytes.Buffer{}
	u.mu.Unlock()
	resolve := u.transmit
	u.transmit = nil
	if resolve == nil {
		return nil
	}
	u.failure = code
	var result [40]byte
	if code != 0 {
		result[0], result[8] = 1, code
	}
	return resolve(result[:])
}
