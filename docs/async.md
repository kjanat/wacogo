# Async components

Use `WithAsync()` for an async component, even if the particular function
you call is synchronous. The loader validates the whole binary, including
imports and nested components. An async WIT declaration and the choice of
core ABI are independent. An async function can have a synchronous lift.

## Running a mixed WASI guest

The [QuickJS test](../examples/jsinterp/p3/) builds a real component with
wasm-rquickjs 0.5.7. It imports WASI 0.3.0 and uses Preview 2 for parts of
the Rust standard library. The following function calls its async export.

```go
func increment(ctx context.Context, wasm io.Reader, n uint32) (uint32, error) {
    e := wacogo.NewEngine(ctx, wacogo.WithAsync())
    defer e.Close(ctx)

    component, err := e.LoadComponent(ctx, wasm)
    if err != nil {
        return 0, err
    }
    defer component.Close(ctx)

    world, err := wasi.NewPreview3World(ctx, e, nil)
    if err != nil {
        return 0, err
    }
    defer world.Close(ctx)

    inst, err := component.Instantiate(ctx, world.Imports()...)
    if err != nil {
        return 0, err
    }
    defer inst.Close(ctx)

    result, err := inst.ExportedFunc("increment").Call(ctx, wacogo.ValU32(n))
    if err != nil {
        return 0, err
    }
    return uint32(result[0].(wacogo.ValU32)), nil
}
```

The example assumes the export has the known signature
`increment: async func(value: u32) -> u32`. Import `context`, `io`,
`github.com/kjanat/wacogo` and `github.com/kjanat/wacogo/wasi`.

## Execution and ownership

`Call` waits for the result. The scheduler drives guest callbacks, waitable
sets, subtask cancellation and stream transfers while the call is active.
A guest may call `task.return` and then suspend. Its results have already
been lifted at that point. The remaining work can resume on a later turn.
Close the instance to unwind suspended work and release handles.

Use one Go caller per component instance. Guest threads run cooperatively
on the same instance and can share linear memory. Use `WithAsyncThreads()`
instead of `WithAsync()` for guests that create or switch those threads.
Independent instances can run on separate goroutines.

A waitable belongs to an instance. A stream or future transfers its readable
end across a component boundary. If you pass a readable from A to B, a read
in B can resume the writer in A. Keep A open and serialize calls to both
instances while they share the channel. Do not copy raw handle indices
between instances. The [binding generator](../cmd/wacogo-witgen/) keeps
generated Go methods synchronous from the caller's perspective.

## Host support

`NewPreview3World` keeps the Preview 2 world and adds the Preview 3 CLI,
clock and random interfaces and the client-side HTTP operations exercised
by QuickJS. The [Python formatter](../examples/python-json/#python-on-wasip3)
runs with only WASI 0.3.0 interfaces and no WASI stubs.

- Configure stdout, stderr, stdin, environment and preopened files via
  `wasi.Config`. Only Preview 2 exposes configured directories. Preview 3
  provides the filesystem interfaces with an empty list of preopens.
- Set `Config.HttpClient` to control outgoing HTTP. The default uses
  `http.DefaultClient`. All pending requests in a world share an 8 MiB
  staging budget. Sending or dropping a request releases its buffer.
  Closing the body stream only ends the upload. An error on the trailers
  future aborts the request before it reaches the transport. The future
  returned by `request.new` reports the transmission result. Trailer fields,
  request options and server-side HTTP are unsupported.
- Raw socket creation and DNS lookups return `access-denied`. This does not
  disable the separate HTTP client.
- Stream reads, output writes and HTTP requests run off the guest scheduler.
  Closing the world also closes a supplied stdin that implements `io.Closer`,
  including `os.Stdin`. Shutdown can wait for an uninterruptible reader or
  writer to return. Context cancellation is
  checked at scheduling boundaries. Interrupting a busy core Wasm loop
  requires a wazero runtime configured to close on context cancellation.

## Testing

From the repository root, install the tools in `mise.toml`, then run

```sh
WAST_STRICT_COMPONENT_INDICES=0 go generate ./testdata
go test ./internal/core -run 'TestSpecConformance/spec/async/' -count=1 -v
go test -race ./internal/async ./internal/canon
```

The conformance harness opts in to cooperative threads. The default engine
continues to reject async binaries. The [QuickJS fixture](../examples/jsinterp/p3/)
is built separately so the Go module does not have to carry a second JS engine.

## Go values

`NewValStream(ValU32(1), ValU32(2))` creates a finite input stream.
`NewValFuture(ValU32(42))` creates a ready future. Use the constructors
from the `wacogo` package and pass them to `Call` like any other value.
Passing a readable end to a guest transfers ownership.

For a returned `*wacogo.ValStream`, call `Next(ctx)` until `io.EOF` or another
error and `Close()` the stream before closing its instance. If a host reader
returns a byte and an error together, `Next` delivers the byte first and the
error on the next call. The WASI completion future settles immediately.

For a returned `*wacogo.ValFuture`, use `Await(ctx)` to consume its value or
`Close()` to abandon it. Serialize these operations with other instance calls.
Generated bindings and `CallRaw` use the underlying handle indices.
