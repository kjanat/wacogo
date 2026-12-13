#!/usr/bin/env bash
set -euo pipefail

file=${1:-CHANGELOG.md}
# The first recorded release compares against v0.3.8.
expected() {
  local label=Unreleased end=HEAD version
  while read -r version; do
    printf '[%s]: https://github.com/kjanat/wacogo/compare/v%s...%s\n' "$label" "$version" "$end"
    label=$version
    end=v$version
  done < <(sed -nE 's/^## \[([0-9]+\.[0-9]+\.[0-9]+)\] - [0-9]{4}-[0-9]{2}-[0-9]{2}$/\1/p' "$file"; echo 0.3.8)
}

grep -Fxq '## [Unreleased]' "$file"
diff -u <(expected) <(grep -E '^\[(Unreleased|[0-9.]+)\]:' "$file")
