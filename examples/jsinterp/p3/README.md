# QuickJS Preview 3 integration test

The guest exports two async functions. The first awaits a JavaScript promise
and returns a number. The second loads a file from a read-only preopen,
awaits 32 timers, overlaps GET and POST requests and writes to stdout.
An in-memory HTTP client echoes the method, request URI and body. No
network access is needed to run the guest. The test reuses one instance
and exercises callback lifts, clocks, streams and futures.

On Linux x86-64, the [QuickJS mise environment](../../../mise.quickjs.toml)
installs Rust, the WASI SDK and wasm-rquickjs-cli for the
[CI job](../../../.github/workflows/test-examples.yml). Bindgen needs the host
libclang shared library, which is already present on GitHub's Ubuntu
runners. The Rust target `wasm32-wasip2` is intentional. The generated code
uses Preview 3 bindings alongside Rust's Preview 2 imports.

From the repository root, run

```bash
mise -E quickjs run test-preview3
```

The task reuses `target/quickjs/p3-async/wrapper.wasm` until a build input changes.

To build to a specific path, pass it to `build-preview3`.
Add `--sync` to build the [synchronous wrapper](../wrapper/) instead.

```bash
mise -E quickjs run build-preview3 target/quickjs/custom.wasm
JSINTERP_WRAPPER="${PWD}/target/quickjs/custom.wasm" go test -count=1 -v ./examples/jsinterp/p3
```
