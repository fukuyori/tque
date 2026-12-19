#!/usr/bin/env bash
# Builds tque-OS-ARCH and tque-server-OS-ARCH (.exe on Windows) into
# .work/build, replacing earlier ones; dist holds packages only. package-zip.sh,
# package-deb.sh and package-pkg.sh package these files without building again.
#
# Usage: bash scripts/build-release.sh [OS] [ARCH] [OUTPUT-DIR]
# The default is this PC; macOS is always arm64.
set -euo pipefail
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
caller_dir=$PWD
cd "$repo"
target_os=${1:-$(go env GOOS)}
default_arch=$(go env GOARCH); [[ "$target_os" != darwin ]] || default_arch=arm64
target_arch=${2:-$default_arch}
out=${3:-"$repo/.work/build"}
[[ "$out" = /* ]] || out="$caller_dir/$out"
case "$target_os" in windows|darwin|linux) ;; *) echo 'Unsupported OS' >&2; exit 2;; esac
case "$target_arch" in amd64|arm64) ;; *) echo 'Unsupported architecture' >&2; exit 2;; esac
# macOS is supported on Apple silicon only.
[[ "$target_os/$target_arch" != darwin/amd64 ]] || { echo 'macOS on Intel is not supported; use arm64.' >&2; exit 2; }
version=$(tr -d '\r\n' < VERSION)
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo 'Invalid VERSION' >&2; exit 2; }
mkdir -p -- "$out"
suffix=''; [[ "$target_os" != windows ]] || suffix=.exe
GOOS="$target_os" GOARCH="$target_arch" CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags '-s -w' -o "$out/tque-$target_os-$target_arch$suffix" .
printf 'Built tque %s (%s/%s)\n' "$version" "$target_os" "$target_arch"
# The server gets its version from VERSION through -X (go:embed cannot reach
# it). On Windows it has no console window; see build-release.ps1.
server_flags="-s -w -X main.version=$version"
[[ "$target_os" != windows ]] || server_flags="$server_flags -H windowsgui"
GOOS="$target_os" GOARCH="$target_arch" CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags "$server_flags" -o "$out/tque-server-$target_os-$target_arch$suffix" ./cmd/tque-server
printf 'Built tque-server %s (%s/%s)\n' "$version" "$target_os" "$target_arch"
