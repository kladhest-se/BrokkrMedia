# BrokkrMedia setup

Extract the Linux archive and open its directory. If building from source, run `go build -trimpath -o brokkrmedia .` in the repository first.

Use a trusted FFmpeg build with ffprobe, AV1 and VP9 decoding, AAC, libx264 and libx265. VAAPI encoding is optional. The installer provisions both binaries in /opt/brokkrmedia/tools. For offline installation, preinstall both there as root.

```sh

sudo ./install.sh
sudoedit /var/lib/brokkrmedia/config.json
sudo /usr/local/sbin/brokkrmediactl check
```

Set Listen to the host's LAN IP with port 8790. The loopback default prevents remote access. Allow TCP 8790 only from authorized clients and admin devices. For external libraries, add aliases and paths such as `"Roots":{"shared":{"tv":"/srv/tv"}}`. Remove unused entries. Source folders require only read and directory traversal access. Each alias must match a folder under the client media root. Allow room for one converted file in the data directory and space for both versions on the client. The client app needs write and hard link support.

Check the encoder list and both VAAPI test results. New installations use CPU only with the veryfast preset. Auto tries GPU encoding then CPU fallback. Decoding uses CPU. Set Encoder to cpu for software encoding or vaapi to prefer the GPU. GPU failures and invalid output trigger one CPU retry. If adding another GPU, identify its render node, set Device and pass the same path to brokkrmediactl check as an extra argument.

From and Until are local whole hours, equal for all day. Conversion hours apply when a conversion or benchmark starts. Scans may run at any hour. Restart after config changes.

```sh
sudo systemctl enable --now brokkrmedia
```

Manual fallback with sudo /usr/local/sbin/brokkrmediactl pair playarr or podarr prints a private code once. Keep codes out of chat and logs. Pairing again rotates that app's credential. Use sudo /usr/local/sbin/brokkrmediactl revoke podarr or substitute playarr to revoke. Both actions restart the worker and can interrupt jobs.

## Client setup

Any third-party client can use the [API](API.md). Application selection is unnecessary. The key contains a unique ID, which also names the shared output folder.

### Optional Synology clients

In BrokkrMedia → Clients, select Add client, enter a name, choose Scan and transcode and save. Copy the generated API key. In Settings → Remote Transcoding → Add connection, enter the HTTPS address, API key and optional local share root. Choose Test and save. Each app trusts the paired server certificate and stores its credential in its private queue file. Protect app data backups.

Start with automatic conversion off. Scan library, convert one eligible SDR video, then verify seeking, audio and Direct Play in Plex on Apple TV. Conversion replaces the original after verification. Keep independent backups. The client removes its rollback copy after the library update succeeds. Pausing restarts interrupted work from scratch on resume. Check failures with sudo journalctl -u brokkrmedia -n 50.

The default is one job across all clients. Use Settings → Workers to select a transcoding device and allow up to eight jobs. It copies compatible video where possible, targets HEVC hvc1 for incompatible 4K and H.264 for smaller material, and uses MP4 with AAC up to stereo. Multichannel audio may be downmixed. HDR, high bit depth, embedded subtitles and multiple tracks are skipped. PodArr processes managed videos only. Automatic conversion in PlayArr allows the factory Best available and Up to 2160p profiles to favor higher resolution over AVC. Available resolution depends on the provider. Plex can still transcode depending on device, subtitles and playback settings.

## HTTPS dashboard

The installer generates a separate admin password on first install. Save it privately and verify the printed SHA-256 certificate fingerprint before signing in. Use https://media-host:8790/ with the host's actual name. Allow the client devices and trusted administrator devices through the firewall. Use username `admin` and the dashboard password. Settings → Security → Dashboard sign-in can disable dashboard sign-in for trusted networks. Sessions expire after eight hours. Reset the password with `sudo /usr/local/sbin/brokkrmediactl admin` while idle. This restarts the service.

The generated browser certificate is self-signed and expires after one year. To use your own trusted certificate, replace web.crt (PEM chain) and web.key (PEM private key) under /var/lib/brokkrmedia with root-owned files readable by the brokkrmedia group only, then restart. Use a DNS name distinct from the reserved client TLS names brokkrmedia, transcodejetty and arrtranscoder. Leave server.key and server.der in place for paired API clients.

When upgrading, run the installer in the extracted directory, then `sudo systemctl restart brokkrmedia`. Existing pairings remain valid. Skip the pair commands for previously linked applications.

The dashboard shows active and submitted waiting jobs, client folder paths, encoders and 100 results per page. It saves the schedule, pause state and activity in /var/lib/brokkrmedia-ui/dashboard.sqlite. The initial hours come from config.json. Edit them in Settings → Workers thereafter. Pause holds new work. Cancel stops an encode or cancels a waiting request on its next retry. Clients retain unsubmitted jobs and retry control. Waiting entries expire after 90 seconds without a retry. Interrupted jobs require a client retry.

## Worker storage

Use HTTPS delivery by leaving Shared base directory empty in each client. The worker still needs read access to the original files through Roots. For example, a client with media root `/media` sends `tv` and the relative filename for files in `/media/tv`. The worker resolves `tv` under incoming/tv or via Roots.shared.tv.

For shared delivery, mount a dedicated directory outside the media libraries and set `"BaseDir": "/mnt/brokkrmedia"` in config.json. The base must exist. On startup the worker creates a UUID subfolder containing `queue` for waiting job records, `working` for temporary files and `finished/<client>` for each configured client. New installations use `/opt/brokkrmedia/data`. Upgrades retain existing paths. Under **Settings → General**, select an existing writable directory while the worker is idle. This immediately overrides BaseDir or legacy WorkDir and Finished settings. The choice persists in `/var/lib/brokkrmedia-ui/data-directory`. Existing files stay in place. Update any client-side shared output mounts to match.

All clients with scan or conversion privileges can read media in `incoming` and aliases in `Roots.shared`. Keep private files elsewhere. The API does not upload originals. Mount library folders under `incoming` using the names sent by your clients, or configure external sources once in `Roots.shared` and restart. Existing private mappings continue to work for previously authorized keys. To share those libraries with new keys, add their aliases to `Roots.shared`.

For a custom mount use a systemd override with the actual worker path.

```ini
[Unit]
RequiresMountsFor=/mnt/brokkrmedia
[Service]
ReadWritePaths=/mnt/brokkrmedia
```

Give the service user write access to the base. Allow each client to traverse the parent directories and read, create and delete files only in its own finished directory. Check group membership, inherited ACLs and umask. Keep working private. Enter the corresponding base path without the worker UUID on the client in Settings → Remote Transcoding. Test and save verifies a temporary marker across both mounts.

BrokkrMedia publishes the verified result by renaming a partial file in the finished folder. The app copies it into a hidden file beside the original, verifies size and SHA-256, then checks the original and commits the import. The finished copy is removed after successful import. Check for retained copies after failed imports or interrupted transfers. Budget space for both copies and the original. Existing downloads are visible in the library while conversion runs.

### Synology shared output with NFS

Example for a separate Linux worker and local DSM packages. Use a dedicated group if other members of `download` should not be able to read, replace or delete every client's finished videos. These settings are optional for HTTPS delivery.

1. In DSM, check the package service accounts for PlayArr and PodArr. Give them traversal of the share and read/write access to their own finished folders, either directly or via a trusted group. Check inherited permissions and explicit denies. Avoid recursive permission changes. With AUTH_SYS, compare the numeric group ID from `getent group download` on both hosts. Check the service UID with `id brokkrmedia` on Linux. Use a unique worker UID that doesn't collide with another NAS user.
2. In DSM Control Panel → Shared Folder → media_brokkrmedia → Edit → NFS Permissions, allow read/write from the worker IP only. Keep the worker's non-root identity. Do not map all users to admin. Use the export path shown by DSM.
3. On Linux, create a matching local group if necessary, replacing GID with the NAS group number. Run `sudo groupadd -g GID download` only if both the name and number are free. Run `sudo usermod -aG download brokkrmedia`. Mount the share at an empty mount point, for example `/mnt/media_brokkrmedia`. Add a persistent mount to /etc/fstab, substituting the NAS address, then mount it and check with findmnt.

```fstab
NAS_IP:/volume1/media_brokkrmedia /mnt/media_brokkrmedia nfs rw,_netdev,nosuid,nodev,noexec 0 0
```

4. Use the dedicated share root directly. Each worker account needs permission to create its own directory there. Grant clients traversal of the share in DSM. Preserve existing ACLs.

5. On the worker use `sudo systemctl edit brokkrmedia` and save this override. Restart with `sudo systemctl restart brokkrmedia` after the mount is present.

```ini
[Unit]
RequiresMountsFor=/mnt/media_brokkrmedia
[Service]
ReadWritePaths=/mnt/media_brokkrmedia
```

6. In Settings → General set Data directory to `/mnt/media_brokkrmedia`. The worker creates its UUID directory automatically. Enable File permissions, group `download`, folder `770`, file `660`. This applies to managed client output directories and new shared files. The finished parent gets 750. It leaves original media, existing MP4s, queue records and scratch files alone. Disabling does not undo existing modes. The worker must own the output directories. If the NAS blocks chmod or chgrp, check export identity, ACLs and group membership. A blank group skips chgrp.
7. In both clients set Shared base directory to `/volume1/media_brokkrmedia` and use Test and save. Each client adds its own finished suffix. This tests access in both directions. Original library mounts are still required.

### Browse server storage

In Settings → General → Data directory, click Browse. Locations includes the current directory, the default data directory, available /shared, /mnt, /media and /srv folders, and Linux NFS and SMB mounts visible to the service. Add other locations with a colon-separated BROKKR_BROWSE_ROOTS environment variable. In open dashboard mode anyone with dashboard access can see folder names in these locations.

Open a folder, choose Use this folder, then Save while idle. Browsing does not change storage. Save checks write access. You can still type a path if a parent directory permits traversal but cannot be listed. The picker does not mount shares or grant systemd write permissions.

### Multiple workers on one share

In Settings → General → Data directory, choose the same dedicated share root on each worker. Each worker creates its own incoming, queue, working and finished directories under its UUID. The service must have write access to the share root. Give each worker its own local state directory. Back up `/var/lib/brokkrmedia-ui/worker-uuid` and preserve it on upgrades. Never clone the state of a running worker to a second instance.

Before upgrading from direct storage, drain jobs and collect pending results. Existing files stay in place. Move any needed incoming files separately or use external Roots.shared mappings. In every client connection use the local share root, e.g. `/volume1/media_brokkrmedia`. PlayArr and PodArr discover the UUID automatically. Test and save each connection. UUIDs separate paths. They do not enforce permissions between users sharing the same group.

## Recovery and resource controls

Install the first upgrade while idle. Later runs of update.sh wait for active worker jobs to finish when the service advertises drain support. Maintenance mode blocks new starts until you turn it off.

Keep the worker workspace on a filesystem that supports hard links. For resumable conversions the working directory holds a checkpoint after encoding. Reconnecting with the same attempt and source revision can restart verification or retrieve an already verified result. An interrupted partial encode starts over. Acknowledging delivery or cancelling releases the checkpoint. Startup cleans old abandoned work files but preserves pending deliveries. Check pending clients before changing storage directories.

Under Settings → Workers → Parallel jobs, set a per-client limit or a Linux CPU affinity limit for each FFmpeg process. Plex protection halves the allowed CPU count while a Plex Transcoder process is visible. Hardware decoding is optional and retries in software on failure. Separate GPU engine figures depend on driver counters. The dashboard retains the latest 250 log events in the service state directory.

## Local processing with shared storage

While idle, open **Settings → General → Local processing directory → Edit**. Choose **Use local cache** for `/var/cache/brokkrmedia` or enter an existing absolute path on a local disk. Save to test write access and hard links. The service uses a private `brokkr-<worker UUID>` subdirectory. With systemd, the standard cache path is writable through CacheDirectory. For another mount, check service permissions and ReadWritePaths. Mount dedicated disks before starting the service.

The shared data directory and client mappings stay unchanged. FFmpeg reads the source in place, writes its output locally and verifies that local file. Shared delivery copies the verified result to a partial file in the finished folder before renaming it. HTTPS delivery streams directly from local storage. Benchmarks and restart checkpoints also use the processing directory.

The free space reserve defaults to 5 GiB. Before starting a new encode, the worker checks for the source size plus 64 MiB above this reserve. This startup check is an estimate. Larger outputs or simultaneous jobs can consume additional space. Keep the directory available until clients acknowledge their results. **Use default** restores the original working directory without moving existing files.
