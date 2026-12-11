#!/usr/bin/env bash
# Print the body of a version's section in CHANGELOG.md: the lines under its
# `## vX.Y.Z` heading up to the next `## ` heading, without leading or trailing
# blank lines. Exits non-zero when the section is missing or empty.
#
# scripts/release.sh uses it as a guard before tagging, and the Release
# workflow uses it for the release notes, so both read the section the same way.
#
# Usage:
#   scripts/changelog-section.sh v0.1.0
#   scripts/changelog-section.sh v0.1.0 path/to/CHANGELOG.md

set -euo pipefail

die() { echo "changelog-section: $*" >&2; exit 1; }

[ "$#" -ge 1 ] && [ "$#" -le 2 ] || die "usage: $0 vX.Y.Z [CHANGELOG.md]"
TAG="$1"
FILE="${2:-$(dirname "$0")/../CHANGELOG.md}"
[ -f "$FILE" ] || die "$FILE not found"

# The heading may carry a date after the version: `## v0.1.0 - 2026-12-11`.
BODY="$(awk -v heading="## ${TAG}" '
    index($0, "## ") == 1 {
        if (found) exit
        if ($0 == heading || index($0, heading " ") == 1) { found = 1; next }
    }
    found {
        lines[++n] = $0
        if ($0 ~ /[^[:space:]]/) { if (!first) first = n; last = n }
    }
    END { for (i = first; first && i <= last; i++) print lines[i] }
' "$FILE")"

[ -n "$BODY" ] || die "$FILE has no non-empty '## ${TAG}' section"
printf '%s\n' "$BODY"
