# Rebuild the embedded QuickJS wrapper

After editing [wrapper.js](wrapper.js) or [wrapper.wit](wrapper.wit), run
these commands from the repository root on Linux x86-64.

```bash
mise -E quickjs,p2 install
mise -E quickjs,p2 run rebuild-wrapper
go test -count=1 ./examples/jsinterp
```

The build replaces `wrapper.wasm`. To test the same source with
[Preview 3](../p3/README.md) without replacing the embedded component, run

```bash
(
  set -euo pipefail
  export MISE_ENV=quickjs
  mise install
  temp=$(mktemp -d)
  trap 'rm -rf "$temp"' EXIT
  export JSINTERP_WRAPPER="$temp/wrapper.wasm"
  mise exec -- bash examples/jsinterp/p3/build.sh "$JSINTERP_WRAPPER" --sync
  mise exec -- go test -count=1 ./examples/jsinterp
)
```
