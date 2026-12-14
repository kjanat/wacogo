#!/usr/bin/env bash
set -euo pipefail

check() {
	FIRST_BASE="$1" LINK_FORMAT="[%s]: https://github.com/$2/compare/v%s...%s"$'\n' \
		bash .github/scripts/check-changelog.sh -
}

reject() {
	if check "$@" >/dev/null 2>&1; then
		printf 'Unexpected success with base %q and repository %q\n' "$1" "$2" >&2
		exit 1
	fi
}

fixture() {
	printf '## [Unreleased]\n## [1.0.0] - 2026-01-01\n[Unreleased]: https://github.com/%s/compare/v1.0.0...HEAD\n' "$1"
	if [[ -n ${2:-} ]]; then
		printf '[1.0.0]: https://github.com/%s/compare/v%s...v1.0.0\n' "$1" "$2"
	fi
}

fixture org/old 0.3.8 | check '' org/old
fixture org/old 0.3.8 | reject 0.4.0 org/old
fixture org/old 0.3.8 | reject '' org/new
fixture org/new 0.4.0 | check 0.4.0 org/new
fixture org/new | reject -n org/new
fixture org/new | reject 0.4.0 org/new
fixture org/new bogus | reject bogus org/new
