# BrokkrMedia setup

Extract the Linux archive and open its directory. If building from source, run `go build -o brokkrmedia .` in the repository first.

Use a trusted FFmpeg build with ffprobe, AV1 and VP9 decoding, AAC, libx264 and libx265. VAAPI encoding is optional. The installer provisions both binaries in /opt/brokkrmedia/tools. For offline installation, preinstall both there as root.

```sh

sudo ./install.sh
sudoedit /var/lib/brokkrmedia/config.json
sudo /usr/local/sbin/brokkrmediactl check
```

Set Listen to the host's LAN IP with port 8790. The loopback default prevents remote access. Allow TCP 8790 only from authorized clients and admin devices. Replace the sample Roots with your own paths and client IDs. Remove unused entries. Source folders require only read and directory traversal access. Each alias must match a share under the NAS prefix. Allow room for one converted file under /var/cache/brokkrmedia and space for both versions on the NAS. The NAS app needs write and hard link support.

Check the encoder list and both VAAPI test results. Auto tries GPU encoding then CPU fallback. Decoding uses CPU. Set Encoder to cpu or vaapi to force one. If adding another GPU, identify its render node, set Device and pass the same path to brokkrmediactl check as an extra argument.

From and Until are local whole hours, equal for all day. Optional PlexTokenFile points to a file with only the Plex token, owned by root with group brokkrmedia and mode 0640. When configured, new jobs wait while Plex has active sessions or is unreachable. Schedule and Plex checks apply at job start. Restart after config changes.

```sh
sudo systemctl enable --now brokkrmedia
```

Manual fallback with sudo /usr/local/sbin/brokkrmediactl pair playarr or podarr prints a private code once. Keep codes out of chat and logs. Pairing again rotates that app's credential. Use sudo /usr/local/sbin/brokkrmediactl revoke podarr or substitute playarr to revoke. Both actions restart the worker and can interrupt jobs.

## Optional Synology clients

Install PlayArr and PodArr through DSM Manual Install. Enable sign-in and use HTTPS. Open Settings → Connections → BrokkrMedia · Optional video conversion. Enter https://media-host:8790 if the NAS resolves that name, or use the LAN IP. Set the prefix to /volume1. Click Connect with BrokkrMedia, check the requesting HTTPS origin in the dashboard and approve the connection. Return to the client and choose Test and save. This rotates the client key immediately. Use the CLI pairing commands only for manual setup. Each app trusts the paired server certificate and stores its credential in its private queue file. Protect app data backups.

Start with automatic conversion off. Scan library, convert one eligible SDR video, then verify seeking, audio and Direct Play in Plex on Apple TV. Conversion replaces the original after verification. Keep independent backups. Hidden .arr-*.bak originals expire after 24 hours. Pausing restarts interrupted work from scratch on resume. Check failures with sudo journalctl -u brokkrmedia -n 50.

The worker processes one file at a time across both apps. It copies compatible video where possible, targets HEVC hvc1 for incompatible 4K and H.264 for smaller material, and uses MP4 with AAC up to stereo. Multichannel audio may be downmixed. HDR, high bit depth, embedded subtitles and multiple tracks are skipped. PodArr processes managed videos only. Automatic conversion in PlayArr allows the factory Best available and Up to 2160p profiles to favor higher resolution over AVC. Available resolution depends on the provider. Plex can still transcode depending on device, subtitles and playback settings.

## HTTPS dashboard

The installer generates a separate admin password on first install. Save it privately and verify the printed SHA-256 certificate fingerprint before signing in. Use https://media-host:8790/ with the host's actual name. Allow the NAS and trusted administrator devices through the firewall. Use username `admin` and the dashboard password. Settings → Security → Dashboard sign-in can disable dashboard sign-in for trusted networks. Sessions expire after eight hours. Reset the password with `sudo /usr/local/sbin/brokkrmediactl admin` while idle. This restarts the service.

The generated browser certificate is self-signed and expires after one year. To use your own trusted certificate, replace web.crt (PEM chain) and web.key (PEM private key) under /var/lib/brokkrmedia with root-owned files readable by the brokkrmedia group only, then restart. Use a DNS name distinct from the reserved client TLS names brokkrmedia, transcodejetty and arrtranscoder. Leave server.key and server.der in place for paired API clients.

When upgrading, run the installer in the extracted directory, then `sudo systemctl restart brokkrmedia`. Existing pairings remain valid. Skip the pair commands for previously linked applications.

The dashboard shows active and submitted waiting jobs, client folder paths, encoders and 100 results per page. It saves the schedule, pause state and activity in /var/lib/brokkrmedia-ui/dashboard.sqlite. The initial hours come from config.json. Edit them in Settings → Workers thereafter. Pause holds new work. Cancel stops an encode or cancels a waiting request on its next retry. Clients retain unsubmitted jobs and retry control. Waiting entries expire after 90 seconds without a retry. Interrupted jobs require a client retry.

## Optional shared finished folders

The default is HTTPS delivery. For shared delivery set Finished in config.json to a map of client IDs to dedicated absolute Linux directories. Keep them outside watched libraries. Use one directory per client. See the example below.

```json
"Finished": {
  "playarr": "/mnt/brokkr-finished/playarr",
  "podarr": "/mnt/brokkr-finished/podarr"
}
```

Set the NAS equivalent under Settings → Connections → BrokkrMedia → Finished folder. Test and save checks a temporary marker across both mounts. The service needs write access in each finished directory. Use matching NFS group IDs and setgid directories so clients can read group-readable output and delete their own completed copies. ProtectSystem=strict requires an explicit allowlist. Run `sudo systemctl edit brokkrmedia` and add the following using actual mount paths.

```ini
[Unit]
RequiresMountsFor=/mnt/brokkr-finished
[Service]
ReadWritePaths=/mnt/brokkr-finished/playarr /mnt/brokkr-finished/podarr
```

Restart the service after changes. Keep WorkDir empty for local scratch space in /var/cache/brokkrmedia. A custom absolute WorkDir must exist and also needs write permissions and a ReadWritePaths entry.

BrokkrMedia publishes the verified result by renaming a partial file in the finished folder. The app copies it into a hidden file beside the original, verifies size and SHA-256, then checks the original and commits the import. The finished copy is removed after successful import. Check for retained copies after failed imports or interrupted transfers. Budget space for both copies and the original. Existing downloads are visible in the library while conversion runs.
