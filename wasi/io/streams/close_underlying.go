package streams

import (
	"io"
	"net"
	"os"
	"sync"
)

// The os, io.Pipe and net.Conn docs allow Close to run during a blocked Read or Write.
func closeInterruptsBlockedIO(closer io.Closer) bool {
	switch closer.(type) {
	case *os.File, *io.PipeReader, *io.PipeWriter, net.Conn:
		return true
	}
	return false
}

func closeUnderlyingAndWaitForWorker(underlying any, worker *sync.WaitGroup) error {
	closer, isCloser := underlying.(io.Closer)
	if !isCloser {
		worker.Wait()
		return nil
	}
	if closeInterruptsBlockedIO(closer) {
		err := closer.Close()
		worker.Wait()
		return err
	}
	worker.Wait()
	return closer.Close()
}
