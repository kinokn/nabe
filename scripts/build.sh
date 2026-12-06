#!/usr/bin/env bash
set -euo pipefail

repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd -- "$repo"

version=${VERSION:-dev}
target="${GOOS:-linux}/${GOARCH:-amd64}"
go_tool=${GO:-go}
identifier='(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)'
semver="^(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)(-${identifier}(\\.${identifier})*)?(\\+[0-9A-Za-z-]+(\\.[0-9A-Za-z-]+)*)?$"
if [[ "$version" != dev && ! "$version" =~ $semver ]]; then
    printf 'Invalid SemVer: %s\n' "$version" >&2
    exit 1
fi

case "${1:-build}" in
    validate-release|validate-preview)
        if [[ "$version" == dev || "$target" != linux/amd64 || $(uname -sm) != 'Linux x86_64' ]]; then
            printf 'Release requires VERSION=<SemVer> and a Linux amd64 build host and target.\n' >&2
            exit 1
        fi
        "$go_tool" version
        git rev-parse --verify HEAD >/dev/null
        if [[ "$1" == validate-release ]]; then
            status=$(git status --porcelain --untracked-files=all)
            if [[ -n "$status" ]]; then
                printf 'Release requires a clean Git worktree. Use make preview for a local build.\n' >&2
                exit 1
            fi
            if ! tag_commit=$(git rev-parse --verify "refs/tags/v$version^{commit}" 2>/dev/null) ||
                [[ "$tag_commit" != "$(git rev-parse HEAD)" ]]; then
                printf 'Release requires Git tag v%s at HEAD.\n' "$version" >&2
                exit 1
            fi
        fi
        for tool in tar gzip sha256sum flock; do command -v "$tool" >/dev/null; done
        exit
        ;;
    build) ;;
    *) exit 2 ;;
esac

commit=$(git rev-parse HEAD 2>/dev/null || printf unknown)
if [[ "$commit" != unknown && -n $(git status --porcelain) ]]; then
    commit+=-dirty
fi
name=nabe
if [[ "$target" == windows/* ]]; then name=nabe.exe; fi
export TMPDIR=${TMPDIR:-$repo/.tmp/tooling}
export TMP="$TMPDIR" TEMP="$TMPDIR"
mkdir -p -- "$TMPDIR" build/bin
staging=$(mktemp -d build/compile.XXXXXXXX)
trap 'rm -rf -- "$staging"' EXIT
CGO_ENABLED=0 GOOS=${target%/*} GOARCH=${target#*/} "$go_tool" build \
    -trimpath -buildvcs=false \
    -ldflags "-X main.version=$version -X main.commit=$commit -X main.platform=$target" \
    -o "$staging/$name" ./cmd/nabe
mv -fT -- "$staging/$name" "build/bin/$name"
