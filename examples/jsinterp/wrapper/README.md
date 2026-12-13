# Rebuilding the QuickJS wrapper

The checked-in component uses WASI Preview 2. To exercise the same WIT and
JavaScript with wasm-rquickjs-cli 0.5.7, install the [Preview 3 build
prerequisites](../p3/README.md) and run the following from the repository root.
It builds into a temporary directory and tests both versions.

```bash
(
  set -euo pipefail
  temp=$(mktemp -d)
  trap 'rm -rf "$temp"' EXIT
  wrapper="$PWD/examples/jsinterp/wrapper"
  mkdir "$temp/wit"
  cp "$wrapper/wrapper.wit" "$temp/wit/"
  wasm-rquickjs generate-wrapper-crate --target wasi-p3 \
    --wit "$temp/wit" --js "$wrapper/wrapper.js" --output "$temp/guest"
  CARGO_PROFILE_DEV_DEBUG=0 cargo build --locked --target wasm32-wasip2 \
    --manifest-path "$temp/guest/Cargo.toml" --target-dir "$temp/target"
  export JSINTERP_WRAPPER="$temp/target/wasm32-wasip2/debug/component.wasm"
  wasm-tools validate --features all "$JSINTERP_WRAPPER"
  go test -count=1 -v ./examples/jsinterp
)
```

This wrapper keeps its synchronous `eval-path` signature. The
[other fixture](../p3/) uses async exports and tests timers and HTTP.
