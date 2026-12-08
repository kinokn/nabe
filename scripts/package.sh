#!/usr/bin/env bash
set -euo pipefail

repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd -- "$repo"
mode=${1:-}
bin_files=(ffmpeg ffprobe DanmakuFactory)
notice=licenses/THIRD_PARTY_NOTICES.md
license_files=("$notice" licenses/Go-dependencies.txt licenses/FFmpeg-GPL-3.0.txt licenses/DanmakuFactory-MIT.txt)
build_info=metadata/BUILD-INFO
packaged_lock=metadata/dependencies.lock
package_files=(README.md LICENSE conf/nabe.example.toml "${license_files[@]}" "$build_info" "$packaged_lock")
dirs=(bin conf data fonts logs tmp licenses metadata)

assert_disposable() {
    local root=$1 file relative
    [[ -e "$root" || -L "$root" ]] || return 0
    if [[ -d "$root" && ! -L "$root" ]]; then
        find "$root" -mindepth 1 -print0 | while IFS= read -r -d '' file; do
            relative=${file#"$root/"}
            case "$relative" in
                bin|conf|data|fonts|logs|tmp|licenses|metadata|docs)
                    [[ -d "$file" && ! -L "$file" ]] && continue ;;
                nabe|LICENSE|README.md|bin/ffmpeg|bin/ffprobe|bin/DanmakuFactory|conf/nabe.example.toml|\
                licenses/THIRD_PARTY_NOTICES.md|licenses/Go-dependencies.txt|licenses/FFmpeg-GPL-3.0.txt|\
                licenses/DanmakuFactory-MIT.txt|metadata/BUILD-INFO|metadata/dependencies.lock)
                    [[ -f "$file" && ! -L "$file" ]] && continue ;;
                # Accept only the known files from older staging layouts.
                THIRD_PARTY_NOTICES.md|VERSION|BUILD-INFO|docs/distribution.md|docs/usage.md|\
                licenses/README.md|licenses/Nabe.txt|licenses/dependencies.lock)
                    [[ -f "$file" && ! -L "$file" ]] && continue ;;
            esac
            printf 'Package contains runtime files or unexpected paths. Preserve them before replacing %s.\n' "$root" >&2
            return 1
        done
        return $?
    fi
    printf 'Unexpected package path %s\n' "$root" >&2
    return 1
}

if [[ "$mode" == clean ]]; then
    if [[ -d build ]]; then
        exec 9>build/package.lock
        flock -x 9
        assert_disposable build/package/nabe
        assert_disposable build/offline/nabe
        rm -rf -- build/package/nabe build/offline/nabe
        rm -f -- build/bin/nabe build/bin/nabe.exe
        rmdir --ignore-fail-on-non-empty build/bin build/package build/offline 2>/dev/null || true
    fi
    exit
fi

if [[ "${GOOS:-linux}/${GOARCH:-amd64}" != linux/amd64 || $(uname -sm) != 'Linux x86_64' ]]; then
    printf 'Portable packages require Linux amd64.\n' >&2
    exit 1
fi

scratch=${TMPDIR:-$repo/.tmp/tooling}
mkdir -p -- build "$scratch"
work=$(mktemp -d "$scratch/package.XXXXXXXX")
publish=
trap 'rm -rf -- "$work"; if [[ -n "$publish" ]]; then rm -rf -- "$publish"; fi' EXIT
epoch=${SOURCE_DATE_EPOCH:-$(git show -s --format=%ct HEAD)}

stage() {
    local root=$1 dependency_dir tool expected actual build toolchain manifest
    mkdir -p -- "$root"/{bin,licenses,metadata}
    mkdir -m 0700 -- "$root"/{conf,data,fonts,logs,tmp}
    install -m 0755 -- build/bin/nabe "$root/nabe"
    if [[ "$mode" == offline ]]; then
        dependency_dir=$(realpath -m -- "${NABE_DEPENDENCY_DIR:-$repo/bin}")
        for tool in "${bin_files[@]}"; do
            install -m 0755 -- "$dependency_dir/$tool" "$root/bin/$tool"
        done
    fi
    install -m 0644 -- configs/nabe.example.toml "$root/conf/"
    install -m 0644 -- LICENSE README.md "$root/"
    install -m 0644 -- "${license_files[@]}" "$root/licenses/"
    install -m 0644 -- third_party/dependencies.lock "$root/$packaged_lock"
    build=$("$root/nabe" --version)
    toolchain=$("${GO:-go}" version -m "$root/nabe")
    manifest=$(sha256sum -- "$root/$packaged_lock")
    printf '%s\ntoolchain=%s\nsource_date_epoch=%s\ndependency_lock_sha256=%s\nbundle=%s\n' \
        "$build" "$(awk 'NR==1 {print $NF}' <<< "$toolchain")" "$epoch" "${manifest%% *}" "$mode" > "$root/$build_info"
    if [[ "$mode" == offline ]]; then
        (cd -- "$root" && sha256sum -- "${bin_files[@]/#/bin/}") >> "$root/$build_info"
    fi
    expected=$(awk -F'|' '/^\| `/ && $5 ~ /Linux/ {gsub(/[` ]/, "", $2); gsub(/[` ]/, "", $3); print $2, $3}' "$notice" | LC_ALL=C sort)
    actual=$(awk '$1 == "dep" {print $2, $3}' <<< "$toolchain" | LC_ALL=C sort)
    if [[ "$expected" != "$actual" ]] || grep -q '^[[:space:]]*=>' <<< "$toolchain"; then
        printf 'Linked modules differ from the Linux license audit in %s.\n' "$notice" >&2
        diff -u <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") >&2 || true
        exit 1
    fi
}

smoke() {
    local root=$1 bundle=$2 file actual expected manifest build version sample="$work/isolated/nabe"
    local paths=(nabe "${package_files[@]}" "${dirs[@]}")
    if [[ "$bundle" == offline ]]; then
        paths+=("${bin_files[@]/#/bin/}")
    fi
    actual=$(find "$root" -mindepth 1 -printf '%P\n' | LC_ALL=C sort)
    expected=$(printf '%s\n' "${paths[@]}" | LC_ALL=C sort)
    if [[ "$actual" != "$expected" ]]; then
        printf 'Unexpected portable package contents.\n' >&2
        diff -u <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") >&2 || true
        exit 1
    fi
    [[ -f "$root/nabe" && ! -L "$root/nabe" && -x "$root/nabe" ]]
    for file in "${package_files[@]}"; do
        [[ -f "$root/$file" && ! -L "$root/$file" ]]
    done
    for file in "${dirs[@]}"; do
        [[ -d "$root/$file" && ! -L "$root/$file" ]]
    done
    IFS= read -r build < "$root/$build_info"
    grep -Fx "bundle=$bundle" "$root/$build_info" >/dev/null
    cmp -- third_party/dependencies.lock "$root/$packaged_lock"
    manifest=$(sha256sum -- "$root/$packaged_lock")
    grep -Fx "dependency_lock_sha256=${manifest%% *}" "$root/$build_info" >/dev/null
    if [[ "$bundle" == offline ]]; then
        for file in "${bin_files[@]}"; do
            [[ -f "$root/bin/$file" && ! -L "$root/bin/$file" && -x "$root/bin/$file" ]]
        done
        actual=$(cd -- "$root" && sha256sum -- "${bin_files[@]/#/bin/}")
        [[ $(tail -n +6 -- "$root/$build_info") == "$actual" ]]
    fi
    mkdir -p -- "$work/isolated" "$work/other-cwd"
    cp -a --reflink=auto -- "$root" "$sample"
    mkdir -- "$sample/input" "$sample/other"
    (
        cd -- "$work/other-cwd"
        version=$(env -i PATH= "$sample/nabe" --version)
        [[ "$version" == "$build" && "$version" == "nabe ${VERSION:-dev} (commit "*", linux/amd64)" ]]
        if [[ "$bundle" != offline ]]; then
            local report
            if report=$(env -i PATH= "$sample/nabe" setup --rescan 2>&1); then
                printf 'An empty portable package unexpectedly found dependencies.\n' >&2
                exit 1
            fi
            [[ "$report" == *"3 dependencies unavailable"* ]]
            env -i PATH= "$sample/nabe" setup --manual > "$work/manual.txt"
            [[ -s "$work/manual.txt" ]]
        fi
        if [[ "$bundle" != offline ]]; then
            cmp -- "$sample/conf/nabe.example.toml" "$sample/conf/nabe.toml"
        fi
        printf 'working_dirs = [\n    "input",\n    "other",\n]\n' > "$sample/conf/nabe.toml"
        env -i PATH= "$sample/nabe" --check
        [[ -s "$sample/data/nabe.db" ]]
    )
    printf 'Portable smoke test passed (%s).\n' "$bundle"
}

archive_stage() {
    local output=$1
    tar --sort=name --mtime="@$epoch" --owner=0 --group=0 --numeric-owner -C "$work" -cf - nabe |
        gzip -n > "$output"
}

smoke_archive() {
    local archive=$1 bundle=$2 extracted="$work/extracted"
    mkdir -- "$extracted"
    tar --extract --gzip --file "$archive" --directory "$extracted" --no-same-owner
    [[ $(find "$extracted" -mindepth 1 -maxdepth 1 -printf '%P\n') == nabe ]]
    [[ -d "$extracted/nabe" && ! -L "$extracted/nabe" ]]
    smoke "$extracted/nabe" "$bundle"
}

case "$mode" in
    package|offline)
        stage "$work/nabe"
        if [[ "$mode" == offline ]]; then
            destination=build/offline
            archive="nabe-v${VERSION:-dev}-linux-amd64-personal-offline.tar.gz"
            archive_stage "$work/$archive"
            smoke_archive "$work/$archive" offline
        else
            destination=build/package
        fi
        mkdir -p -- "$destination"
        exec 9>build/package.lock
        flock -x 9
        assert_disposable "$destination/nabe"
        rm -rf -- "$destination/nabe"
        mv -T -- "$work/nabe" "$destination/nabe"
        if [[ "$mode" == offline ]]; then
            mv -fT -- "$work/$archive" "$destination/$archive"
            printf 'Personal offline archive written to %s/%s\n' "$destination" "$archive"
        fi
        printf 'Package assembled in %s/nabe\n' "$destination"
        ;;
    smoke-test)
        exec 9>build/package.lock
        flock -s 9
        smoke "$repo/build/package/nabe" package
        ;;
    release|preview)
        stage "$work/nabe"
        # Use an asset name that GitHub can upload without renaming it.
        archive="nabe-v${VERSION/+/_}-linux-amd64.tar.gz"
        destination=dist
        if [[ "$mode" == preview ]]; then
            archive="nabe-v$VERSION-linux-amd64-preview.tar.gz"
            destination=dist/preview
        else
            bash scripts/build.sh validate-release >/dev/null
            grep -Fx "nabe $VERSION (commit $(git rev-parse HEAD), linux/amd64)" "$work/nabe/$build_info" >/dev/null
        fi
        mkdir -p -- "$destination"
        publish=$(mktemp -d "$repo/$destination/.release.XXXXXXXX")
        archive_stage "$publish/$archive"
        smoke_archive "$publish/$archive" "$mode"
        (cd -- "$publish" && sha256sum -- "$archive" > "$archive.sha256" && sha256sum --check "$archive.sha256")
        (
            cd -- "$destination"
            flock -x 9
            if [[ "$mode" == release && ( -e "$archive" || -L "$archive" ||
                                          -e "$archive.sha256" || -L "$archive.sha256" ) ]]; then
                printf 'Release artifacts already exist for v%s.\n' "$VERSION" >&2
                exit 1
            fi
            shopt -s nullglob
            # Preserve checksums only for other verified archives from this packaging mode.
            {
                for existing in nabe-v*-linux-amd64*.tar.gz; do
                    if [[ "$existing" != "$archive" && -f "$existing.sha256" ]]; then
                        cat -- "$existing.sha256"
                    fi
                done
                cat -- "$publish/$archive.sha256"
            } | LC_ALL=C sort -k2 > "$publish/SHA256SUMS"
            if [[ "$mode" == release ]]; then
                ln -T -- "$publish/$archive" "$archive"
                ln -T -- "$publish/$archive.sha256" "$archive.sha256"
            else
                mv -fT -- "$publish/$archive" "$archive"
                mv -fT -- "$publish/$archive.sha256" "$archive.sha256"
            fi
            mv -fT -- "$publish/SHA256SUMS" SHA256SUMS
        ) 9>"$destination/.release.lock"
        printf 'Archive written to %s/%s\n' "$destination" "$archive"
        ;;
    *) exit 2 ;;
esac
