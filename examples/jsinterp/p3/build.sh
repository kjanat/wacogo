#!/usr/bin/env bash
# Build the unmodified default Preview 3 profile outside the source tree.
set -euo pipefail

output=${1:?usage: build.sh path/to/wrapper.wasm}
here=$(cd "$(dirname "$0")" && pwd)
temp=$(mktemp -d)
trap 'rm -rf "$temp"' EXIT

wasm-rquickjs --version | grep -Fx 'wasm-rquickjs-cli 0.5.7'
wasm-rquickjs generate-wrapper-crate --target wasi-p3 \
	--wit "$here/wit" --js "$here/wrapper.js" --output "$temp/guest"

# The generated crate ships its lockfile. Rust's std imports P2 while
# the generated bindings target P3.
CARGO_PROFILE_DEV_DEBUG=0 cargo build --locked --target wasm32-wasip2 \
	--manifest-path "$temp/guest/Cargo.toml" --target-dir "$temp/target"
component="$temp/target/wasm32-wasip2/debug/component.wasm"
wasm-tools validate --features all "$component"
cp "$component" "$output"
