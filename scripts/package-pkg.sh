#!/usr/bin/env bash
# Builds the macOS installer of the server, dist/tque-server-<version>-macos.pkg
# (arm64 and x86_64), signs it with Developer ID, has it notarized by Apple and
# staples the ticket. Runs on macOS only. Build both executables first:
#   bash scripts/build-release.sh darwin arm64
#   bash scripts/build-release.sh darwin amd64
#
# Usage: bash scripts/package-pkg.sh [options]
#   --skip-notarize   sign, but do not submit to Apple
#   --unsigned        neither sign nor notarize (for testing only)
#   --output DIR      output folder (default: dist)
#
# Environment:
#   TQUE_APP_SIGN_IDENTITY        "Developer ID Application: ..." (default: the
#                                 only one in the keychain)
#   TQUE_INSTALLER_SIGN_IDENTITY  "Developer ID Installer: ..." (likewise)
#   TQUE_NOTARY_PROFILE           notarytool keychain profile (default: notarytool)
#
# Store the notarization credentials once; the password is asked for:
#   xcrun notarytool store-credentials notarytool --apple-id ID --team-id TEAM
set -euo pipefail
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
caller_dir=$PWD
cd "$repo"
label=io.github.fukuyori.tque-server
min_macos=13.0 # the oldest macOS supported by the Go version in go.mod
sign=1 notarize=1 out="$repo/dist"
die() { echo "Error: $*" >&2; exit 1; }
while [[ $# -gt 0 ]]; do
    case "$1" in
        --skip-notarize) notarize=0; shift ;;
        --unsigned) sign=0 notarize=0; shift ;;
        --output) [[ -n "${2:-}" ]] || die '--output needs a folder'; out=$2; shift 2 ;;
        -h|--help) sed -n '2,/^set -euo/{/^set -euo/d;s/^# \{0,1\}//;p;}' "$repo/scripts/package-pkg.sh"; exit 0 ;;
        *) die "unknown option: $1" ;;
    esac
done
[[ "$out" = /* ]] || out="$caller_dir/$out"
[[ "$(uname -s)" == Darwin ]] || die 'this script runs on macOS only'
for tool in go lipo codesign pkgbuild productbuild pkgutil security xcrun; do
    command -v "$tool" >/dev/null || die "$tool not found"
done
version=$(tr -d '\r\n' < VERSION)
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die 'invalid VERSION'
[[ -s LICENSE ]] && ! grep -Fq '{{COPYRIGHT_HOLDER}}' LICENSE || die 'LICENSE is missing or unresolved'

. scripts/built-binary.sh
arm64=$(built_binary tque-server darwin arm64)
amd64=$(built_binary tque-server darwin amd64)

# The only valid identity of a kind; more than one must be chosen explicitly.
# One certificate held in several keychains is listed several times.
identity() {
    local found
    found=$(security find-identity -v | sed -n "s/^ *[0-9]*) \([0-9A-F]\{40\}\) \"\($1: [^\"]*\)\".*/\1 \2/p" | sort -u)
    [[ -n "$found" ]] || die "no valid \"$1\" certificate in the keychain"
    [[ "$found" != *$'\n'* ]] || die "several \"$1\" certificates; set $2 to the name or SHA-1 of one of:
$found"
    printf '%s' "${found#* }"
}
app_id=${TQUE_APP_SIGN_IDENTITY:-}
installer_id=${TQUE_INSTALLER_SIGN_IDENTITY:-}
profile=${TQUE_NOTARY_PROFILE:-notarytool}
# Check every credential before packaging.
if [[ $sign == 1 ]]; then
    [[ -n "$app_id" ]] || app_id=$(identity 'Developer ID Application' TQUE_APP_SIGN_IDENTITY)
    [[ -n "$installer_id" ]] || installer_id=$(identity 'Developer ID Installer' TQUE_INSTALLER_SIGN_IDENTITY)
fi
if [[ $notarize == 1 ]]; then
    xcrun notarytool history --keychain-profile "$profile" >/dev/null ||
        die "cannot use the notarytool profile \"$profile\"; see --help"
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/tque-pkg.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
root="$work/root"
mkdir -p "$root/docs" "$work/resources"

bash scripts/collect-licenses.sh "$root/third-party-licenses/arm64" "$arm64" darwin arm64
bash scripts/collect-licenses.sh "$root/third-party-licenses/amd64" "$amd64" darwin amd64
lipo -create "$arm64" "$amd64" -output "$root/tque-server"
chmod 755 "$root/tque-server"
if [[ $sign == 1 ]]; then
    codesign --force --timestamp --options runtime --identifier "$label" --sign "$app_id" "$root/tque-server"
else
    codesign --force --identifier "$label" --sign - "$root/tque-server"
fi
codesign --verify --strict --verbose=2 "$root/tque-server"
[[ "$("$root/tque-server" --version)" == "tque-server version $version" ]] || die 'the built server does not report the version'

install -m 755 installer/macos/uninstall.sh "$root/uninstall.sh"
cp "service/darwin/$label.plist" LICENSE README.md README.ja.md CHANGELOG.md "$root/"
cp docs/user-manual.md docs/user-manual.ja.md "$root/docs/"
cp -R docs/images "$root/docs/"
cp LICENSE "$work/resources/LICENSE.txt"
mkdir "$work/scripts"
install -m 755 installer/macos/scripts/preinstall installer/macos/scripts/postinstall "$work/scripts/"
# Extended attributes would become ._ files in the package.
xattr -cr "$root"

# The install location is relative to the home folder (domains below).
pkgbuild --root "$root" --scripts "$work/scripts" --identifier "$label" --version "$version" \
    --install-location /.local/lib/tque-server --ownership recommended "$work/component.pkg"
cat > "$work/distribution.xml" <<X
<?xml version="1.0" encoding="utf-8"?>
<installer-gui-script minSpecVersion="2">
    <title>tque server $version</title>
    <license file="LICENSE.txt"/>
    <options customize="never" require-scripts="false" hostArchitectures="arm64,x86_64"/>
    <domains enable_anywhere="false" enable_currentUserHome="true" enable_localSystem="false"/>
    <volume-check><allowed-os-versions><os-version min="$min_macos"/></allowed-os-versions></volume-check>
    <choices-outline><line choice="default"><line choice="server"/></line></choices-outline>
    <choice id="default"/>
    <choice id="server" visible="false"><pkg-ref id="$label"/></choice>
    <pkg-ref id="$label" version="$version" onConclusion="none">component.pkg</pkg-ref>
</installer-gui-script>
X
name="tque-server-$version-macos.pkg"
[[ $sign == 1 ]] || name="tque-server-$version-macos-unsigned.pkg"
set -- --distribution "$work/distribution.xml" --resources "$work/resources" --package-path "$work"
[[ $sign == 0 ]] || set -- "$@" --sign "$installer_id" --timestamp
productbuild "$@" "$work/$name"
[[ $sign == 0 ]] || pkgutil --check-signature "$work/$name"

if [[ $notarize == 1 ]]; then
    echo 'Submitting to Apple for notarization; this can take several minutes.'
    # notarytool can end successfully for a rejected package: check the status.
    xcrun notarytool submit "$work/$name" --keychain-profile "$profile" --wait \
        --output-format plist > "$work/result.plist" || { cat "$work/result.plist" >&2; die 'notarization failed'; }
    id=$(plutil -extract id raw "$work/result.plist")
    status=$(plutil -extract status raw "$work/result.plist")
    echo "Submission $id: $status"
    if [[ "$status" != Accepted ]]; then
        xcrun notarytool log "$id" --keychain-profile "$profile" >&2 || true
        die 'Apple did not accept the package'
    fi
    xcrun stapler staple "$work/$name"
    xcrun stapler validate "$work/$name"
    spctl --assess --type install --verbose=4 "$work/$name"
fi

# Only a complete package replaces an earlier one.
mkdir -p "$out"
mv -f "$work/$name" "$out/$name"
(cd "$out" && shasum -a 256 "$name" > "$name.sha256")
echo "Packaged: $out/$name"
[[ $sign == 1 ]] || echo 'Not signed: for testing only.'
[[ $sign == 0 || $notarize == 1 ]] || echo 'Not notarized: macOS blocks it on other Macs.'
