#!/usr/bin/env bash
#USAGE arg "<output>" help="Destination .wasm file"
#USAGE flag "--sync" help="Build the synchronous eval-path export"
set -euo pipefail

if [[ ! -v usage_output ]]; then
	exec mise -E quickjs run build-preview3 "$@"
fi

here=$(cd "$(dirname "$0")" && pwd)
variant=p3-async

wit="${here}/wit"
js="${here}/wrapper.js"
if [[ ${usage_sync:-false} == true ]]; then
	variant=p3-sync
	wit="${here}/../wrapper/wit"
	js="${here}/../wrapper/wrapper.js"
fi

wasm-rquickjs --version | grep -Fx 'wasm-rquickjs-cli 0.5.7'
work="${here}/../../../target/quickjs/${variant}"
mkdir -p "${work}"
exec 9>"${work}/build.lock"
flock 9
rm -rf -- "${work}/guest"
wasm-rquickjs generate-wrapper-crate --target wasi-p3 \
	--wit "${wit}" --js "${js}" --output "${work}/guest"

# The 0.5.7 template always includes futures-concurrency (unused) and
# rand_core_06 (only used by crypto-full). Optional dependencies keep the
# shipped lockfile valid without compiling them for the default profile.
sed -i.bak '
	/^crypto-full = \[$/a\
  "dep:rand_core_06",
	s/^futures-concurrency = \("[^"]*"\)$/futures-concurrency = { version = \1, optional = true }/
	/^rand_core_06 = /s/ }$/, optional = true }/
' "${work}/guest/Cargo.toml"

# The generated crate ships its lockfile. Rust's std imports P2 while
# the generated bindings target P3.
CARGO_PROFILE_DEV_DEBUG=0 cargo build --locked --target wasm32-wasip2 \
	--manifest-path "${work}/guest/Cargo.toml" --target-dir "${work}/target"
component="${work}/target/wasm32-wasip2/debug/component.wasm"
wasm-tools validate --features all "${component}"
cp -- "${component}" "${work}/wrapper.new"
mv -f -- "${work}/wrapper.new" "${usage_output:?}"
