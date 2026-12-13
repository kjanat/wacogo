package async

import "errors"

// IsStopped reports whether the scheduler interrupted a suspended operation.
// Host adapters must propagate these errors unchanged to the scheduler instead
// of turning them into a successful return carrying a WIT error.
func IsStopped(err error) bool {
	return errors.Is(err, errCancelled) || errors.Is(err, errStopped)
}
