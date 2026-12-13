package wacogo

import "github.com/kjanat/wacogo/internal/canon"

// ValStream is the readable end of a component stream. Next reads one value,
// returning io.EOF after the writer closes. Close releases the end. Passing
// the stream to Func.Call transfers ownership. Serialize operations with
// calls to the producing instance and close the stream before the instance.
type ValStream = canon.ValStream

// ValFuture is the readable end of a component future. Await consumes its
// value and closes the end. Call Close to abandon a future. As with ValStream,
// passing it to Func.Call transfers ownership to the guest.
type ValFuture = canon.ValFuture

// NewValStream creates a finite stream. Each element must match the declared
// component payload type. Use nil elements for a stream without a payload.
func NewValStream(values ...Val) *ValStream { return canon.NewValStream(values...) }

// NewValFuture creates a ready future. Use nil for a future without a payload.
func NewValFuture(value Val) *ValFuture { return canon.NewValFuture(value) }
