#!/usr/bin/env bash
set -euo pipefail

repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
image=golang@sha256:d2d2bc1c84f7e60d7d2438a3836ae7d0c847f4888464e7ec9ba3a1339a1ee804
# Go 1.24.13 on Debian trixie, with gcc for the race detector.
mkdir -p -- "$repo"/.tmp/{docker/home,tooling}
terminal=()
if [[ -t 0 && -t 1 ]]; then
    terminal=(-it)
fi
exec docker run --rm "${terminal[@]}" --user "$(id -u):$(id -g)" \
    --mount "type=bind,source=$repo,target=/workspace" --workdir /workspace \
    --env HOME=/workspace/.tmp/docker/home \
    --env GOCACHE=/workspace/.tmp/docker/build --env GOMODCACHE=/workspace/.tmp/docker/mod \
    --env TMPDIR=/workspace/.tmp/tooling --env TMP=/workspace/.tmp/tooling --env TEMP=/workspace/.tmp/tooling \
    --env GOTOOLCHAIN=local --env TERM --env NABE_DEPENDENCY_DIR --env SOURCE_DATE_EPOCH \
    "$image" "$@"
