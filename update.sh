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

update_server() {
    echo 'Updating BrokkrMedia source (fast-forward only)…'
    as_root git pull --ff-only
    echo 'Building BrokkrMedia…'
    as_root env GOTOOLCHAIN=auto CGO_ENABLED=0 go build -trimpath -o brokkrmedia .
    echo 'Installing BrokkrMedia…'
    as_root ./install.sh
    echo 'Restarting BrokkrMedia…'
    as_root systemctl restart brokkrmedia
    as_root systemctl is-active --quiet brokkrmedia
    echo 'Checking media tools…'
    as_root /usr/local/sbin/brokkrmediactl check
    echo 'BrokkrMedia update complete.'
}

update_server
