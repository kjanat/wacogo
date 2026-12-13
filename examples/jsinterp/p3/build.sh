#!/usr/bin/env bash
# Build the default Preview 3 profile outside the source tree.
set -euo pipefail

if (($# < 1 || $# > 2)) || [[ $# == 2 && $2 != --sync ]]; then
	echo 'usage: build.sh path/to/wrapper.wasm [--sync]' >&2
	exit 2
fi
output=$1
here=$(cd "$(dirname "$0")" && pwd)
temp=$(mktemp -d)
trap 'rm -rf "$temp"' EXIT

wit="$here/wit"
js="$here/wrapper.js"
if [[ ${2:-} == --sync ]]; then
	wit="$temp/wit"
	mkdir "$wit"
	cp "$here/../wrapper/wrapper.wit" "$wit/"
	js="$here/../wrapper/wrapper.js"
fi

# bindgen also probes a clang executable for include directories. Mixing
# the host's built-in headers with the SDK's breaks stdint.h's include_next.
export CLANG_PATH="${WASI_SDK:?set WASI_SDK to the WASI SDK directory}/bin/clang"
resource_dir=$("$CLANG_PATH" -print-resource-dir)
export BINDGEN_EXTRA_CLANG_ARGS_wasm32_wasip2="-resource-dir=\"$resource_dir\""

wasm-rquickjs --version | grep -Fx 'wasm-rquickjs-cli 0.5.7'
wasm-rquickjs generate-wrapper-crate --target wasi-p3 \
	--wit "$wit" --js "$js" --output "$temp/guest"

# The 0.5.7 template always includes futures-concurrency (unused) and
# rand_core_06 (only used by crypto-full). Optional dependencies keep the
# shipped lockfile valid without compiling them for the default profile.
sed -i.bak '
	/^crypto-full = \[$/a\
  "dep:rand_core_06",
	s/^futures-concurrency = \("[^"]*"\)$/futures-concurrency = { version = \1, optional = true }/
	/^rand_core_06 = /s/ }$/, optional = true }/
' "$temp/guest/Cargo.toml"

# The generated crate ships its lockfile. Rust's std imports P2 while
# the generated bindings target P3.
CARGO_PROFILE_DEV_DEBUG=0 cargo build --locked --target wasm32-wasip2 \
	--manifest-path "$temp/guest/Cargo.toml" --target-dir "$temp/target"
component="$temp/target/wasm32-wasip2/debug/component.wasm"
wasm-tools validate --features all "$component"
cp "$component" "$output"
