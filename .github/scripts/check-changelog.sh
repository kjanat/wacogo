#!/usr/bin/env bash
set -euo pipefail

FIRST_BASE=${FIRST_BASE:-0.3.8}
if [[ ! ${FIRST_BASE} =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
	printf 'Invalid CHANGELOG first-base: expected MAJOR.MINOR.PATCH, got %q\n' "${FIRST_BASE}" >&2
	exit 1
fi

changelog=$(cat "${1:-CHANGELOG.md}")
expected() {
	local label=Unreleased end=HEAD version
	while read -r version; do
		printf "${LINK_FORMAT}" "${label}" "${version}" "${end}"
		label="${version}"
		end="v${version}"
	done < <(
		sed -nE 's/^## \[([0-9]+\.[0-9]+\.[0-9]+)\] - [0-9]{4}-[0-9]{2}-[0-9]{2}$/\1/p' <<<"${changelog}"
		printf '%s\n' "${FIRST_BASE}"
	)
}

grep -Fxq '## [Unreleased]' <<<"${changelog}"
diff -u <(expected) <(grep -E '^\[(Unreleased|[0-9.]+)\]:' <<<"${changelog}")
