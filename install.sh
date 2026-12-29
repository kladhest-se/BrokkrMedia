#!/bin/sh
set -eu
cd "$(dirname "$0")"
test "$(id -u)" = 0 || { echo 'Run with sudo';exit 1; }
test "$(uname -m)" = x86_64 || exit 1
old=/var/lib/transcodejetty
dest=/var/lib/brokkrmedia
case "${1:-}" in
 --migrate)
  test ! -e "$dest/config.json" && test ! -e "$dest/server.key" || { echo 'Existing BrokkrMedia configuration. Migration aborted.'; exit 1; }
  for f in config.json server.key server.der; do test -f "$old/$f" || { echo "Missing $old/$f";exit 1; };done
  if systemctl is-active --quiet transcodejetty; then echo 'Stop TranscodeJetty before migration';exit 1;fi
  ;;
 "") ;;
 *) echo 'Usage: ./install.sh [--migrate]';exit 1;;
esac
sh ./install-tools.sh
getent group brokkrmedia >/dev/null || groupadd --system brokkrmedia
id brokkrmedia >/dev/null 2>&1 || useradd --system -g brokkrmedia -d /var/lib/brokkrmedia -s /usr/sbin/nologin brokkrmedia
if getent group render >/dev/null; then usermod -aG render brokkrmedia;fi
install -d -m 0750 -o root -g brokkrmedia /var/lib/brokkrmedia
install -d -m 0700 -o brokkrmedia -g brokkrmedia /var/cache/brokkrmedia
test -d /opt/brokkrmedia/data || install -d -m 0750 -o brokkrmedia -g brokkrmedia /opt/brokkrmedia/data
install -D -m 0755 brokkrmedia /opt/brokkrmedia/bin/brokkrmedia
install -D -m 0755 brokkrmediactl /opt/brokkrmedia/bin/brokkrmediactl
# Keep the existing command available on the administrator's PATH.
mkdir -p /usr/local/sbin
ln -sfnT /opt/brokkrmedia/bin/brokkrmediactl /usr/local/sbin/brokkrmediactl
id brokkrbuild >/dev/null 2>&1 || useradd --system -d /nonexistent -s /usr/sbin/nologin brokkrbuild
install -m 0755 brokkrmedia /opt/brokkrmedia/bin/update-builder
install -m 0755 apply-update /opt/brokkrmedia/bin/apply-update
install -m 0644 brokkrmedia.service brokkrmedia-update.path brokkrmedia-update.service /etc/systemd/system/
if [ "${1:-}" = --migrate ]; then
 for f in "$old"/server.key "$old"/server.der "$old"/*.hash "$old"/config.json; do
  test -f "$f" || continue
  install -o root -g brokkrmedia -m 0640 "$f" "$dest/"
 done
elif [ ! -e /var/lib/brokkrmedia/config.json ]; then
 install -o root -g brokkrmedia -m 0640 config.example.json /var/lib/brokkrmedia/config.json
fi
cd /var/lib/brokkrmedia
if [ ! -e server.key ];then
 /opt/brokkrmedia/bin/brokkrmedia init
 chgrp brokkrmedia server.key server.der
 chmod 0640 server.key server.der
fi
if [ ! -e admin.digest ]; then
 echo "Save this private dashboard password now"
 /opt/brokkrmedia/bin/brokkrmedia admin
 chgrp brokkrmedia admin.digest
 chmod 0640 admin.digest
fi
if [ ! -e web.crt ] && [ ! -e web.key ]; then
 /opt/brokkrmedia/bin/brokkrmedia webcert
 chgrp brokkrmedia web.crt web.key
 chmod 0640 web.crt web.key
fi
echo "Verify the dashboard HTTPS certificate fingerprint before signing in"
openssl x509 -in web.crt -noout -fingerprint -sha256
systemctl daemon-reload
systemctl enable --now brokkrmedia-update.path
echo 'Edit /var/lib/brokkrmedia/config.json, then run systemctl enable --now brokkrmedia'
