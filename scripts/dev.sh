#!/usr/bin/env bash
set -euo pipefail

repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd -- "$repo"
if [[ "${GOOS:-linux}/${GOARCH:-amd64}" != linux/amd64 || $(uname -sm) != 'Linux x86_64' ]]; then
    printf 'make dev requires Linux amd64.\n' >&2
    exit 1
fi

deps=$(realpath -m -- "${NABE_DEPENDENCY_DIR:-$repo/bin}")
mkdir -p -- .dev/bin
for tool in ffmpeg ffprobe DanmakuFactory; do
    dest=".dev/bin/$tool"
    if [[ -f "$deps/$tool" && -x "$deps/$tool" && ! -e "$dest" && ! -L "$dest" ]]; then
        ln -sT -- "$(realpath --relative-to=.dev/bin -- "$deps/$tool")" "$dest"
    fi
done
binary=$(mktemp .dev/.nabe-build.XXXXXXXX)
trap 'rm -f -- "$binary"' EXIT
install -m 0755 -- build/bin/nabe "$binary"
mv -fT -- "$binary" .dev/nabe

if [[ ! -e .dev/conf/nabe.toml && ! -L .dev/conf/nabe.toml ]]; then
    for legacy in nabe.local.conf nabe.conf; do
        if [[ -f "$legacy" ]]; then
            .dev/nabe --import-config "$legacy"
            break
        fi
    done
fi
exec .dev/nabe "$@"
