#!/usr/bin/env bash
set -euo pipefail
check() { bash tools/changelog/check.sh "$@"; }
check
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
for edit in 's/\.\.\.HEAD/...wrong/' '/^## \[Unreleased\]/a ## [999.0.0] - 2099-01-01' '/^\[Unreleased\]:/p'; do
  sed "$edit" CHANGELOG.md >"$tmp"
  if check "$tmp" >/dev/null; then
    echo "Accepted invalid changelog after $edit" >&2
    exit 1
  fi
done
