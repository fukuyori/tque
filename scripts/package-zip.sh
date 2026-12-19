#!/usr/bin/env bash
# Makes tque-<version>-<os>-<arch>.zip with the client and the server, and its
# .sha256. Run build-release.sh for the same OS and CPU first.
#
# Usage: bash scripts/package-zip.sh [OS] [ARCH] [OUTPUT-DIR]
set -euo pipefail
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
caller_dir=$PWD
cd "$repo"
target_os=${1:-$(go env GOOS)}
default_arch=$(go env GOARCH); [[ "$target_os" != darwin ]] || default_arch=arm64
target_arch=${2:-$default_arch}
out=${3:-"$repo/dist"}
[[ "$out" = /* ]] || out="$caller_dir/$out"
case "$target_os" in windows|darwin|linux) ;; *) echo 'Unsupported OS' >&2; exit 2;; esac
case "$target_arch" in amd64|arm64) ;; *) echo 'Unsupported architecture' >&2; exit 2;; esac
# macOS is supported on Apple silicon only.
[[ "$target_os/$target_arch" != darwin/amd64 ]] || { echo 'macOS on Intel is not supported; use arm64.' >&2; exit 2; }
version=$(tr -d '\r\n' < VERSION)
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo 'Invalid VERSION' >&2; exit 1; }
[[ -s LICENSE ]] || { echo 'Finalize copyright holder and create LICENSE before packaging.' >&2; exit 1; }
if grep -Fq '{{COPYRIGHT_HOLDER}}' LICENSE; then
    echo 'LICENSE still contains an unresolved copyright holder.' >&2
    exit 1
fi
command -v zip >/dev/null || { echo 'zip is required; install it before packaging.' >&2; exit 1; }
. scripts/built-binary.sh
client=$(built_binary tque "$target_os" "$target_arch")
server=$(built_binary tque-server "$target_os" "$target_arch")
mkdir -p -- "$out"
out=$(cd -- "$out" && pwd)
name="tque-$version-$target_os-$target_arch"
archive="$out/$name.zip"
work=$(mktemp -d "${TMPDIR:-/tmp}/tque-zip.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
stage="$work/$name"
mkdir -p -- "$stage"
suffix=''; [[ "$target_os" != windows ]] || suffix=.exe
cp -- "$client" "$stage/tque$suffix"
cp -- "$server" "$stage/tque-server$suffix"
chmod 755 "$stage/tque$suffix" "$stage/tque-server$suffix"
# Files to register the server with systemd or launchd.
if [[ "$target_os" != windows ]]; then
    mkdir -p "$stage/service"
    cp -- "service/$target_os/"* "$stage/service/"
fi
cp LICENSE README.md README.ja.md CHANGELOG.md "$stage/"
mkdir -p "$stage/docs"
cp docs/user-manual.md docs/user-manual.ja.md "$stage/docs/"
# Pictures the manuals link to.
cp -R docs/images "$stage/docs/"
bash scripts/collect-licenses.sh "$stage/third-party-licenses" "$stage/tque$suffix" "$target_os" "$target_arch"
bash scripts/collect-licenses.sh "$stage/third-party-licenses-server" "$stage/tque-server$suffix" "$target_os" "$target_arch"
(cd "$work" && zip -q -r "$name.zip" "$name")
# Only a complete archive replaces an earlier one.
mv -f -- "$work/$name.zip" "$archive"
(cd "$out" && if command -v sha256sum >/dev/null; then
    sha256sum "$name.zip" > "$name.zip.sha256"
else
    shasum -a 256 "$name.zip" > "$name.zip.sha256"
fi)
printf 'Packaged: %s\n' "$archive"
