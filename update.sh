#!/bin/sh
set -eu

# Run from anywhere. Pass a checkout path for non-default installations.
cd "${1:-/opt/brokkrmedia/src}"
as_root() {
    if [ "$(id -u)" -eq 0 ]; then
        "$@"
    else
        sudo "$@"
    fi
}

startup_failed() {
    echo 'BrokkrMedia failed to start or restarted unexpectedly. Recent service log:' >&2
    as_root journalctl -u brokkrmedia.service -b -n 25 --no-pager >&2 || true
    exit 1
}

check_worker() {
    as_root systemctl is-active --quiet brokkrmedia || startup_failed
    current=$(as_root systemctl show -p MainPID --value brokkrmedia) || startup_failed
    [ "$current" = "$worker_pid" ] || startup_failed
}

update_server() {
    echo 'Updating BrokkrMedia source (fast-forward only)…'
    as_root git pull --ff-only
    echo 'Building BrokkrMedia…'
    as_root env GOTOOLCHAIN=auto CGO_ENABLED=0 go build -trimpath -o brokkrmedia .
    state=/var/lib/brokkrmedia-ui
    if as_root systemctl is-active --quiet brokkrmedia && as_root test -f "$state/drain-supported"; then
        echo 'Waiting for running jobs to finish…'
        trap 'as_root rm -f "$state/drain" "$state/idle"' EXIT
        as_root rm -f "$state/idle"
        as_root runuser -u brokkrmedia -- touch "$state/drain"
        until as_root test -f "$state/idle"; do
            as_root systemctl is-active --quiet brokkrmedia || startup_failed
            as_root runuser -u brokkrmedia -- touch "$state/drain"
            sleep 2
        done
    fi
    echo 'Installing BrokkrMedia…'
    as_root ./install.sh
    echo 'Restarting BrokkrMedia…'
    as_root systemctl restart brokkrmedia || startup_failed
    worker_pid=$(as_root systemctl show -p MainPID --value brokkrmedia) || startup_failed
    case "$worker_pid" in ""|0) startup_failed ;; esac
    sleep 3
    check_worker
    echo 'Checking media tools…'
    as_root /usr/local/sbin/brokkrmediactl check
    check_worker
    echo 'BrokkrMedia update complete.'
}

update_server
