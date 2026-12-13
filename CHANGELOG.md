# Changelog

## [Unreleased]

### Changed

- `wacogo-witgen generate` now defaults to gofumpt. Use `--format gofmt` to generate outside a Go module.

## [0.5.0] - 2026-12-13

### Added

- `WithAsync()` enables async functions, callbacks, futures and streams. `WithAsyncThreads()` also enables cooperative guest threads. Both options are experimental.
- `wasi.NewPreview3World` links mixed Preview 2 and Preview 3 guests, including wasm-rquickjs 0.5.7. See [async components](docs/async.md) for the supported interfaces and limits.
- `wacogo-witgen` accepts async WIT functions, streams and futures.

## [0.4.1] - 2026-12-13

### Fixed

- `wasi:cli/stdin.get-stdin` returns a new handle on each call, and every handle reads from one shared stream. Dropping a handle leaves the stream readable through the others. A composition of two components adapted from Preview 1 instantiates, with each adapter calling `get-stdin` at startup.
- Closing the stdin instance, or the `World` that holds it, stops the stdin reader and closes it if it is an `io.Closer`, whether or not a guest called `get-stdin`. A `World` built with `os.Stdin` closes `os.Stdin`.
- Dropping an `IOReaderInputStream` or `IOWriterOutputStream` closes an `*os.File`, `*io.PipeReader`, `*io.PipeWriter` or `net.Conn` before it waits for the stream's goroutine. This unblocks idle Go pipes. Some blocking file descriptors can still delay shutdown. Any other `io.Closer` is closed after the goroutine stops.

## [0.4.0] - 2026-12-13

### Added

- `WithMapTypes` lets an engine load components that use `map<K, V>`. A map value crosses the Go boundary as a `*ValList` of two-field records, the key in field `"0"` and the value in field `"1"`, in the order the component wrote them, duplicate keys included. `TypeMap` describes the type. Without the option, loading fails with `` `map` requires the component model map feature ``.
- `wasmparser` decodes `map` types (opcode `0x63`) behind `FeatureMap`, rejects keys other than `bool`, the integer types, `char` and `string`, and rejects values that contain an `own`, `borrow` or `error-context`.

### Fixed

- `syncspec` replaces the fixture mirror only after the whole archive extracts and its gzip checksum and length verify. Validation errors preserve the old mirror. Rename failures attempt rollback. See [manual recovery](tools/syncspec/README.md) for interrupted installs.
- `syncspec` refuses to run when `UPSTREAM.txt` or `skip.json` is not a regular file, and rejects archive members inside either name.
- An outer alias of a type that refers to a resource is rejected when it crosses a component type, including one nested in an instance type or written inline as an import's type. Instance type boundaries remain transparent. This follows component-model #776 and wasm-tools 1.264.0.
- An outer alias inside a component or instance type may only alias a type or a core type. Aliases of components were accepted.
- When both sides of a call use `latin1+utf16`, a UTF-16 string whose code points all fit in Latin-1 arrives as Latin-1.
- Import and export names must be strongly unique: `foo-bar` conflicts with `foobar`, and `[static]foo-bar.FO-ob-AR` with `foo-bar`.
- A canon `realloc` option without `memory` is rejected.
- A core module section with a component header, or a component section with a module header, is rejected.
- A core instantiation argument must use the instance sort byte `0x12`.
- A variant case must end in a zero byte.
- A core type section accepts `0x00`-prefixed non-final and final function subtypes with no explicit supertype. Explicit supertype references are rejected rather than ignored. A module type accepts non-final subtypes.

### Changed

- Parse errors use the wording of wasm-tools: `invalid leading byte (0xN) for ...`, `unexpected end-of-file`, `malformed section id` and `malformed UTF-8 encoding`.
- Empty label errors name the kind of label, and an out-of-range enum discriminant in a transfer traps with `invalid variant discriminant`.
- A misaligned `realloc` result traps with `realloc return: result not aligned: unaligned pointer`.
- `wasmparser.VariantCase` and `wasmparser.VariantCaseDesc` drop the `Refines` field.
- The spec mirror tracks component-model `fcdecfa`.

## [0.3.10] - 2026-12-12

### Added

- `wacogo-witgen generate --format gofumpt` formats generated bindings with gofumpt v0.12.0 and all of its extra rules. The language version and module path come from the `go.mod` that contains `--out`, and generation fails when there is none. `--format gofmt` is the default.

### Changed

- Require `mvdan.cc/gofumpt` v0.12.0 and `golang.org/x/mod` v0.44.0.
- Update `github.com/kjanat/wazero` from v1.12.2 to v1.12.3.
- Update `github.com/kjanat/go-modules` from v0.11.1 to v0.13.1.
- Update `golang.org/x/sys` from v0.50.0 to v0.51.0.
- Update `golang.org/x/tools` from v0.53.0 to v0.54.0.
- Build with Go 1.27.5.
- Go sources and generated WASI bindings group adjacent parameters of the same type and separate top-level declarations with blank lines. Exported signatures keep their types.
- The `python-json` example prefixes formatter errors with `format-json:`.

### Fixed

- On amd64 without AVX2, a zero `memory.fill` in compiled code clears every byte when all vector registers are live.
- In compiled code, `memory.size` returns 65536 for a memory of 65536 pages.
- The interpreter traps a misaligned atomic access past the end of memory as out of bounds, as compiled code does.
- The compiler runs on Android.

## [0.3.9] - 2026-11-24

### Changed

- v0.3.6 and v0.3.7 are retracted. v0.3.6 traps guests on body read errors. v0.3.7 also panics on valid components and forbids `Content-Length`.

### Fixed

- Outer aliases of components share the aliased component. A few-KB component that aliases the previous level twice at each of 40 levels loads and instantiates in linear time and memory.
- Outer aliases of types bind in the scope that defines them, including after the component leaves that scope.
- `incoming-body.finish` returns `future-trailers` that become ready once the body is received, with the response trailers or the receive error as an `error-code`.
- `http-error-code` returns the `error-code` of a failed body stream.
- A `Content-Length` the guest sets becomes the request's length. A write past it, `outgoing-body.finish` after a different number of bytes, and `handle` without a body fail with `HTTP-request-body-size`, as in wasmtime-wasi-http.
- A guest can write an outgoing body before or after `handle`, and `outgoing-body.finish` without a write stream succeeds.
- Dropping an incoming body or its stream closes the response without reading the rest of it.
- `blocking-write-and-flush` reports a write failure as `last-operation-failed`.
- `syncspec` confines archive extraction to the fixture mirror and rejects duplicate `.wast` entries without overwriting the first copy.

[Unreleased]: https://github.com/kjanat/wacogo/compare/v0.5.0...HEAD
[0.5.0]: https://github.com/kjanat/wacogo/compare/v0.4.1...v0.5.0
[0.4.1]: https://github.com/kjanat/wacogo/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/kjanat/wacogo/compare/v0.3.10...v0.4.0
[0.3.10]: https://github.com/kjanat/wacogo/compare/v0.3.9...v0.3.10
[0.3.9]: https://github.com/kjanat/wacogo/compare/v0.3.8...v0.3.9
