# QuickJS Preview 3 integration test

The guest exports two async functions. The first awaits a JavaScript promise
and returns a number. The second loads a file from a read-only preopen,
waits for a timer, issues GET and POST requests and writes to stdout.
An in-memory HTTP client echoes the method, request URI and body. No
network access is needed to run the guest. The test reuses one instance
and exercises callback lifts, clocks, streams and futures.

The [Linux CI job](../../../.github/workflows/test-examples.yml) builds the
default wasm-rquickjs-cli 0.5.7 profile with Rust 1.100.1, the
`wasm32-wasip2` target, libclang 18, WASI SDK 24 and wasm-tools.
The target name is intentional. The generated Rust code uses Preview 3
bindings alongside the Rust standard library's Preview 2 imports.

Run from the repository root with these tools installed. Set `WASI_SDK`
to the SDK directory and `LIBCLANG_PATH` to the directory containing
`libclang.so` if it is outside the system search path.

```bash
(
  set -euo pipefail
  temp=$(mktemp -d)
  trap 'rm -rf "$temp"' EXIT
  export JSINTERP_P3_WRAPPER="$temp/quickjs.wasm"
  bash examples/jsinterp/p3/build.sh "$JSINTERP_P3_WRAPPER"
  go test -count=1 -v ./examples/jsinterp/p3
  echo 'await new Promise(resolve => setTimeout(resolve, 1)); console.log("ready");' >"$temp/timer.js"
  JSINTERP_WRAPPER="$JSINTERP_P3_WRAPPER" go run ./examples/jsinterp "$temp/timer.js"
)
```

The test skips when `JSINTERP_P3_WRAPPER` is unset. You can point it at
an existing build to avoid recompiling the guest.
