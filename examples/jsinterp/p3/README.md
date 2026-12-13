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
libclang shared library, which is already present on Ubuntu 24.04 GitHub
runners. The Rust target `wasm32-wasip2` is intentional. The generated code
uses Preview 3 bindings alongside Rust's Preview 2 imports.

Run from the repository root with mise activated.

```bash
(
  set -euo pipefail
  export MISE_ENV=quickjs
  mise install
  eval "$(mise env -s bash)"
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
