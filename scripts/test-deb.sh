#!/usr/bin/env bash
# Installs the Debian package of the server, runs the server with systemd for the current
# user, and removes the package. It changes the system: run it in CI only.
set -euxo pipefail
[[ "${CI:-}" == true ]] || { echo 'Run this in CI only.' >&2; exit 1; }
deb=$(realpath -- "${1:?Package is required}")
version=$(dpkg-deb -f "$deb" Version)
# The client is not in the package; build one to use the server with.
client=$(mktemp -d)/tque
(cd "$(dirname -- "${BASH_SOURCE[0]}")/.." && go build -o "$client" .)
wait_running() {
    for _ in $(seq 30); do tque-server --status && return 0; sleep 1; done
    journalctl --user -u tque-server --no-pager | tail -30 || true
    return 1
}
# A user manager is needed even without a login session.
sudo loginctl enable-linger "$(id -un)"
XDG_RUNTIME_DIR=/run/user/$(id -u); export XDG_RUNTIME_DIR
export DBUS_SESSION_BUS_ADDRESS="unix:path=$XDG_RUNTIME_DIR/bus"
for _ in $(seq 30); do [[ ! -S "$XDG_RUNTIME_DIR/bus" ]] || break; sleep 1; done

sudo apt-get install -y "$deb"
[[ "$(tque-server --version)" == "tque-server version $version" ]]
[[ ! -e /usr/bin/tque ]]
[[ "$(stat -c '%U %a' /usr/bin/tque-server)" == 'root 755' ]]
! tque-server --status # the installation does not start it
systemctl --user enable --now tque-server
wait_running
"$client" newproject 'deb test'

systemctl --user reload tque-server
wait_running
first=$(systemctl --user show -p MainPID --value tque-server)
kill -9 "$first"
for _ in $(seq 30); do
    now=$(systemctl --user show -p MainPID --value tque-server)
    [[ "$now" == 0 || "$now" == "$first" ]] || break
    sleep 1
done
wait_running
[[ "$(systemctl --user show -p MainPID --value tque-server)" != "$first" ]]

sudo apt-get install -y --reinstall "$deb"
systemctl --user daemon-reload
systemctl --user restart tque-server
wait_running
"$client" ls | grep 'deb test'

systemctl --user disable --now tque-server
sudo apt-get remove -y tque-server
[[ ! -e /usr/bin/tque-server && ! -e /usr/lib/systemd/user/tque-server.service ]]
[[ -f "$HOME/.local/share/tque/db/tque.db" ]]
