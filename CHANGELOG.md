# Changelog

## [Unreleased]

### Fixed

- `syncspec` replaces the fixture mirror only after the whole archive extracts and its gzip checksum and length verify. A failed sync leaves the previous mirror in place; a backup cleanup failure after installation is reported as a warning.
- `syncspec` refuses to run when `UPSTREAM.txt` or `skip.json` is not a regular file, and rejects archive members inside either name.
- An outer alias of a type that refers to a resource is rejected when it crosses a component type, including one nested in an instance type or written inline as an import's type. Instance type boundaries remain transparent. This follows component-model #776 and wasm-tools 1.264.0.
- An outer alias inside a component or instance type may only alias a type or a core type. Aliases of components were accepted.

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

[Unreleased]: https://github.com/kjanat/wacogo/compare/v0.3.10...HEAD
[0.3.10]: https://github.com/kjanat/wacogo/compare/v0.3.9...v0.3.10
[0.3.9]: https://github.com/kjanat/wacogo/compare/v0.3.8...v0.3.9
