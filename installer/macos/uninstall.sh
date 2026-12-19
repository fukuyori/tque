#!/bin/bash
# Removes the tque server installed by the macOS package. The database, the
# backups, the token and ~/.tque/config.json are kept.
label=io.github.fukuyori.tque-server
lib="$HOME/.local/lib/tque-server"
link="$HOME/.local/bin/tque-server"

if [ -x "$lib/tque-server" ] && ! "$lib/tque-server" --quit; then
    echo "The tque server did not stop. Nothing was removed." >&2
    exit 1
fi
launchctl bootout "gui/$(id -u)/$label" 2>/dev/null
rm -f "$HOME/Library/LaunchAgents/$label.plist"
# Leave a command that was installed by hand from the ZIP.
[ "$(readlink "$link")" != ../lib/tque-server/tque-server ] || rm -f "$link"
rm -rf "$lib"
pkgutil --volume "$HOME" --forget "$label" >/dev/null 2>&1
echo "Removed the tque server. Its data is kept in ~/Library/Application Support/tque."
