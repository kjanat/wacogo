#!/usr/bin/env bash
set -euo pipefail
shopt -s inherit_errexit

FIRST_BASE=${FIRST_BASE:-0.3.8}
if [[ ! ${FIRST_BASE} =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
	printf 'Invalid CHANGELOG first-base: expected MAJOR.MINOR.PATCH, got %q\n' "${FIRST_BASE}" >&2
	exit 1
fi

changelog=$(cat "${1:-CHANGELOG.md}")
grep -Fxq '## [Unreleased]' <<<"${changelog}"
versions=$(
	sed -nE 's/^## \[([0-9]+\.[0-9]+\.[0-9]+)\] - [0-9]{4}-[0-9]{2}-[0-9]{2}$/\1/p' <<<"${changelog}"
	printf '%s\n' "${FIRST_BASE}"
)
actual=$(grep -E '^\[(Unreleased|[0-9.]+)\]:' <<<"${changelog}")

expected() {
	local label=Unreleased end=HEAD version
	while read -r version; do
		# The workflow supplies the format. Versions are data arguments.
		# shellcheck disable=SC2059
		printf "${LINK_FORMAT:?}" "${label}" "${version}" "${end}"
		label="${version}"
		end="v${version}"
	done <<<"${versions}"
}

links=$(expected)
diff -u /dev/fd/3 - 3<<<"${links}" <<<"${actual}"
