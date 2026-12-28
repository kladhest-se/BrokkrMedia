## Existing TranscodeJetty installations only

Upgrade both clients first. They still accept the original paired certificate. Pause jobs and wait until the worker is idle. Extract the BrokkrMedia archive and run these commands from its directory instead of the fresh installation steps.

```sh
sudo systemctl disable --now transcodejetty
sudo ./install.sh --migrate
sudoedit /var/lib/brokkrmedia/config.json
sudo /usr/local/sbin/brokkrmediactl check
sudo systemctl enable --now brokkrmedia
```

Migration copies the original configuration, certificate, key and credential hashes on the same host. Keep the same address and port. Skip pairing commands to keep existing credentials. Verify the new brokkrmedia user can access media and any Plex token file. The installer copies an existing private FFmpeg pair from /opt/brokkrmedia/bin into /opt/brokkrmedia/tools or downloads a verified pair if needed. Verify both client connections before resuming jobs. Third-party clients using migrated certificates should keep the original TLS name transcodejetty.

The old files remain in place. To roll back before changing credentials, disable and stop brokkrmedia and enable and start transcodejetty.
