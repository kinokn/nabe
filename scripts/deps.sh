#!/usr/bin/env bash
set -euo pipefail

repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
dependency_dir=$(realpath -m -- "${NABE_DEPENDENCY_DIR:-$repo/bin}")
mkdir -p -- "${TMPDIR:-$repo/.tmp/tooling}"
work=$(mktemp -d "${TMPDIR:-$repo/.tmp/tooling}/nabe-deps.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p -- "$work/bin"
for tool in ffmpeg ffprobe DanmakuFactory; do
    ln -s -- "$dependency_dir/$tool" "$work/bin/$tool"
done
env PATH= "$repo/build/bin/nabe" setup --rescan --app-root "$work"
