# Rebuilding the QuickJS wrapper

The checked-in component was built with wasm-rquickjs-cli 0.4.15 and
`--target wasi-p2` in release mode. To exercise the same WIT and
JavaScript with wasm-rquickjs-cli 0.5.7, install the [Preview 3 build
prerequisites](../p3/README.md) and run the following from the repository root.
It builds into a temporary directory and tests both versions.

```bash
(
  set -euo pipefail
  export MISE_ENV=quickjs
  mise install
  eval "$(mise env -s bash)"
  temp=$(mktemp -d)
  trap 'rm -rf "$temp"' EXIT
  export JSINTERP_WRAPPER="$temp/wrapper.wasm"
  bash examples/jsinterp/p3/build.sh "$JSINTERP_WRAPPER" --sync
  go test -count=1 -v ./examples/jsinterp
)
```

This wrapper keeps its synchronous `eval-path` signature. The
[other fixture](../p3/) uses async exports and tests timers and HTTP.
