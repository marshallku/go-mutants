#!/usr/bin/env bash
# Cut a go-mutants release: check the tree, run the checks, then tag the
# pushed tip of master as vX.Y.Z and push that tag, which triggers
# .github/workflows/release.yml to build and publish the release.
#
# The git tag is the only record of the version: there is no version file and
# no bump commit. Release binaries get the tag linked in with -ldflags, and
# `go install ...@vX.Y.Z` reports it from the module's build info.
#
# Tags with plain git on purpose: a checked-in release tool must run from any
# clone without a personal commit wrapper.
#
# Usage:
#   scripts/release.sh patch            # bump the latest v* tag (also: minor, major)
#   scripts/release.sh 0.2.0            # an exact version; a leading `v` is tolerated
#   scripts/release.sh 0.2.0 --dry-run  # every guard and check, but no tag and no push
#   scripts/release.sh --help
#
# Before running it, add a `## vX.Y.Z` section to CHANGELOG.md, commit it and
# push master. With no tags yet, patch/minor/major bump from 0.0.0.

set -euo pipefail

DEFAULT_BRANCH="master"
ACTIONS_URL="https://github.com/marshallku/go-mutants/actions"

die() { echo "release: $*" >&2; exit 1; }

usage() {
    sed -n '2,/^set -euo/p' "$0" | grep -E '^#( |$)' | sed -E 's/^# ?//'
}

ARG=""
DRY_RUN=0
for arg in "$@"; do
    case "$arg" in
        -h|--help) usage; exit 0 ;;
        --dry-run) DRY_RUN=1 ;;
        -*) die "unknown flag: $arg (see --help)" ;;
        *)
            [ -z "$ARG" ] || die "version/level given twice: '$ARG' and '$arg'"
            ARG="$arg"
            ;;
    esac
done
[ -n "$ARG" ] || { usage >&2; echo >&2; die "a version or bump level is required, e.g. scripts/release.sh patch"; }

ROOT="$(git rev-parse --show-toplevel 2>/dev/null)" || die "not inside a git repository"
cd "$ROOT"

SEMVER='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'

# Prints "major minor patch" of an X.Y.Z version.
split_version() {
    [[ "$1" =~ $SEMVER ]] || return 1
    echo "${BASH_REMATCH[1]} ${BASH_REMATCH[2]} ${BASH_REMATCH[3]}"
}

# Succeeds when X.Y.Z $1 is greater than X.Y.Z $2; `sort -V` is missing on older macOS.
version_gt() {
    local a b i
    read -r -a a <<< "$(split_version "$1")"
    read -r -a b <<< "$(split_version "$2")"
    for i in 0 1 2; do
        [ "${a[$i]}" -gt "${b[$i]}" ] && return 0
        [ "${a[$i]}" -lt "${b[$i]}" ] && return 1
    done
    return 1
}

BRANCH="$(git rev-parse --abbrev-ref HEAD)"
[ "$BRANCH" = "$DEFAULT_BRANCH" ] || die "on branch '$BRANCH', not '$DEFAULT_BRANCH'"
[ -z "$(git status --porcelain)" ] || die "working tree is dirty; commit or stash first"

case "$ARG" in
    major|minor|patch) ;;
    *)
        VERSION="${ARG#v}"
        split_version "$VERSION" >/dev/null || die "'$ARG' is not a valid version (expected X.Y.Z, e.g. 0.2.0)"
        ;;
esac

# --no-prune-tags: with fetch.pruneTags set, a fetch would delete local tags, even in a dry run.
git fetch --quiet --no-prune --no-prune-tags --tags origin || die "could not fetch origin"
git rev-parse -q --verify "origin/${DEFAULT_BRANCH}" >/dev/null || die "origin/${DEFAULT_BRANCH} does not exist"
[ "$(git rev-parse HEAD)" = "$(git rev-parse "origin/${DEFAULT_BRANCH}")" ] \
    || die "local ${DEFAULT_BRANCH} differs from origin/${DEFAULT_BRANCH}; push or pull first so the tag points at the pushed tip"

LATEST=""
while IFS= read -r tag; do
    candidate="${tag#v}"
    split_version "$candidate" >/dev/null || continue
    if [ -z "$LATEST" ] || version_gt "$candidate" "$LATEST"; then
        LATEST="$candidate"
    fi
done < <(git tag -l 'v*')

case "$ARG" in
    major|minor|patch)
        read -r major minor patch <<< "$(split_version "${LATEST:-0.0.0}")"
        case "$ARG" in
            major) VERSION="$((major + 1)).0.0" ;;
            minor) VERSION="${major}.$((minor + 1)).0" ;;
            patch) VERSION="${major}.${minor}.$((patch + 1))" ;;
        esac
        ;;
esac
TAG="v${VERSION}"

# The fetch above brought in every tag of origin, and fails rather than clobber a local tag of the same name.
git rev-parse -q --verify "refs/tags/${TAG}" >/dev/null && die "tag ${TAG} already exists (locally or on origin)"
if [ -n "$LATEST" ]; then
    version_gt "$VERSION" "$LATEST" || die "${VERSION} is not greater than the latest tag v${LATEST}"
fi

scripts/changelog-section.sh "$TAG" >/dev/null || die "add a non-empty '## ${TAG}' section to CHANGELOG.md first"

echo "release: ${LATEST:-none} -> ${VERSION} (tag ${TAG} at $(git rev-parse --short HEAD))"

echo "release: gofmt -l ."
UNFORMATTED="$(gofmt -l .)"
[ -z "$UNFORMATTED" ] || die "gofmt would change:"$'\n'"$UNFORMATTED"
echo "release: go vet ./..."
go vet ./...
echo "release: go test -count=1 ./..."
go test -count=1 ./...

if [ "$DRY_RUN" -eq 1 ]; then
    echo "release: --dry-run; would run:"
    echo "  git tag -a ${TAG} -m ${TAG}"
    echo "  git push origin refs/tags/${TAG}"
    exit 0
fi

git tag -a "$TAG" -m "$TAG"
git push origin "refs/tags/${TAG}" \
    || die "push failed; the local tag ${TAG} remains (git tag -d ${TAG} to retry)"
echo "release: pushed ${TAG}. Watch the Release workflow at:"
echo "  ${ACTIONS_URL}"
