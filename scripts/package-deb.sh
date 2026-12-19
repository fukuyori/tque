#!/usr/bin/env bash
# Builds the Debian package tque-server_<version>_<arch>.deb with the server
# and its systemd user unit. The client is in the ZIP, as on Windows and macOS.
# Run build-release.sh first. The server is not started: each user who wants it
# enables the unit.
#
# Usage: bash scripts/package-deb.sh [amd64|arm64] [OUTPUT-DIR]
set -euo pipefail
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
caller_dir=$PWD
cd "$repo"
arch=${1:-$(go env GOARCH)} # Debian uses the same names for both
out=${2:-"$repo/dist"}
[[ "$out" = /* ]] || out="$caller_dir/$out"
case "$arch" in amd64|arm64) ;; *) echo 'Unsupported architecture' >&2; exit 2;; esac
command -v dpkg-deb >/dev/null || { echo 'dpkg-deb is required.' >&2; exit 1; }
version=$(tr -d '\r\n' < VERSION)
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo 'Invalid VERSION' >&2; exit 1; }
if [[ ! -s LICENSE ]] || grep -Fq '{{COPYRIGHT_HOLDER}}' LICENSE; then
    echo 'LICENSE is missing or unresolved.' >&2; exit 1
fi
umask 022
. scripts/built-binary.sh
server=$(built_binary tque-server linux "$arch")
work=$(mktemp -d "${TMPDIR:-/tmp}/tque-deb.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
root="$work/root"
doc="$root/usr/share/doc/tque-server"
mkdir -p "$root/DEBIAN" "$doc"

install -D -m 755 "$server" "$root/usr/bin/tque-server"
bash scripts/collect-licenses.sh "$doc/third-party-licenses" "$root/usr/bin/tque-server" linux "$arch"
mkdir -p "$root/usr/lib/systemd/user"
unit="$root/usr/lib/systemd/user/tque-server.service"
{
    echo '# Start the server for yourself with: systemctl --user enable --now tque-server'
    sed -e '/^#/d' -e 's|%h/\.local/bin/|/usr/bin/|' service/linux/tque-server.service
} > "$unit"
if [[ $(grep -c '=/usr/bin/tque-server' "$unit") != 2 ]] || grep -q '%h' "$unit"; then
    echo 'Unexpected service/linux/tque-server.service' >&2; exit 1
fi
install -m 644 LICENSE "$doc/copyright"
install -m 644 README.md README.ja.md docs/user-manual.md docs/user-manual.ja.md "$doc/"
gzip -9n < CHANGELOG.md > "$doc/changelog.gz"
# The manuals link to docs/images and ../README; keep those links working.
mkdir -p "$doc/images"
install -m 644 docs/images/* "$doc/images/"
sed -i 's|(\.\./README|(README|g' "$doc"/user-manual*.md
sed -i 's|(docs/user-manual|(user-manual|g' "$doc"/README*.md

cat > "$root/DEBIAN/control" <<X
Package: tque-server
Version: $version
Architecture: $arch
Maintainer: fukuyori <fukuyori@users.noreply.github.com>
Installed-Size: $(du -sk --exclude=DEBIAN "$root" | cut -f1)
Section: utils
Priority: optional
Homepage: https://github.com/fukuyori/tque
Description: server of the tque task manager
 tque manages tasks from a command line and an interactive terminal screen.
 The tasks are kept by tque-server, which runs on one PC. This package holds
 the server only; the client, tque, is distributed as a ZIP file.
 .
 The server is not started by the installation. To run it for yourself:
 systemctl --user enable --now tque-server
X
(cd "$root" && find usr -type f -print0 | sort -z | xargs -0 md5sum) > "$root/DEBIAN/md5sums"

name="tque-server_${version}_$arch.deb"
# xz is read by every supported Debian and Ubuntu release.
dpkg-deb --root-owner-group -Zxz --build "$root" "$work/$name"
# Only a complete package replaces an earlier one.
mkdir -p "$out"
mv -f "$work/$name" "$out/$name"
(cd "$out" && sha256sum "$name" > "$name.sha256")
echo "Packaged: $out/$name"
