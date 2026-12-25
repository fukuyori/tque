#!/usr/bin/env bash
# Installs, updates and removes the unsigned server package for the current
# user, with launchd. It changes the home folder: run it in CI only.
set -euxo pipefail
[[ "${CI:-}" == true ]] || { echo 'Run this in CI only.' >&2; exit 1; }
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
pkg=${1:?Package is required}
label=io.github.fukuyori.tque-server
server="$HOME/.local/bin/tque-server"
agent="$HOME/Library/LaunchAgents/$label.plist"
data="$HOME/Library/Application Support/tque"
wait_running() {
    for _ in $(seq 30); do "$server" --status && return 0; sleep 1; done
    launchctl print "gui/$(id -u)/$label" || true
    cat "$data/server/server.log" || true
    tail -50 /var/log/install.log || true
    return 1
}
pid() { launchctl print "gui/$(id -u)/$label" | awk '$1 == "pid" {print $3; exit}'; }
before=$(stat -f %Lp "$HOME/Library")

installer -pkg "$pkg" -target CurrentUserHomeDirectory
wait_running
[[ "$(stat -f %Lp "$HOME/Library")" == "$before" ]]
[[ "$(stat -f %Su "$HOME/.local/lib/tque-server/tque-server")" == "$(id -un)" ]]
(cd "$repo" && go run . newproject 'pkg test')

# launchd restarts the server after a crash, but not after --quit.
first=$(pid); kill -9 "$first"
for _ in $(seq 60); do [[ -z "$(pid)" || "$(pid)" == "$first" ]] || break; sleep 1; done
wait_running
[[ "$(pid)" != "$first" ]]

# An update stops the server, replaces it and starts it again.
second=$(pid)
installer -pkg "$pkg" -target CurrentUserHomeDirectory
wait_running
[[ "$(pid)" != "$second" ]]
(cd "$repo" && go run . ls) | grep 'pkg test'

"$server" --quit
sleep 35 # longer than ThrottleInterval
! "$server" --status

"$HOME/.local/lib/tque-server/uninstall.sh"
[[ ! -e "$server" && ! -L "$server" && ! -e "$agent" && ! -e "$HOME/.local/lib/tque-server" ]]
[[ -f "$data/db/tque.db" ]]
