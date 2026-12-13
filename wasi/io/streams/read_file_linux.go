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
	// Go's poller already handles deadlines and Close for nonblocking files.
	var flags int
	var flagErr error
	if err := raw.Control(func(fd uintptr) {
		flags, flagErr = unix.FcntlInt(fd, unix.F_GETFL, 0)
	}); err != nil {
		return 0, err
	}
	if flagErr != nil {
		return 0, flagErr
	}
	if flags&unix.O_NONBLOCK != 0 {
		return f.Read(b)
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
