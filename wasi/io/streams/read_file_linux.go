package streams

import (
	"context"
	"os"

	"golang.org/x/sys/unix"
)

// Inherited blocking pipes bypass Go's poller. Wait for data before
// entering Read without changing descriptor flags shared with the parent.
func readFile(ctx context.Context, f *os.File, b []byte) (int, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return 0, err
	}
	for ctx.Err() == nil {
		var n int
		var pollErr error
		err = raw.Control(func(fd uintptr) {
			fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
			n, pollErr = unix.Poll(fds, 50)
		})
		if err != nil {
			return 0, err
		}
		if pollErr == unix.EINTR {
			continue
		}
		if pollErr != nil {
			return 0, pollErr
		}
		if n > 0 {
			return f.Read(b)
		}
	}
	return 0, ctx.Err()
}
