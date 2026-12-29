# BrokkrMedia

BrokkrMedia is a self-hosted video conversion service for Linux. It reads videos from shared storage and returns a verified MP4 to the requesting client. The client decides where to save it.

Manage submitted jobs, history and conversion hours in the password-protected HTTPS dashboard. Use HTTPS delivery or a shared finished folder.

## Install from GitHub

Use an x86-64 Linux host with systemd, Git, OpenSSL, Go, curl, tar, xz and sha256sum. On openSUSE Leap 16.1, install the build tools with `sudo zypper install git openssl go1.26 curl tar xz coreutils`. Go can download the toolchain required by [go.mod](go.mod) on the first build.

### 1. Clone and install

Run this from any directory. Git creates `src` during the clone, even if `/opt/brokkrmedia/bin` already contains FFmpeg. If you already have the checkout, follow [Update from the checkout](#update-from-the-checkout). As root, omit `sudo`.

```sh
sudo mkdir -p /opt/brokkrmedia &&
cd /opt/brokkrmedia &&
sudo git clone https://github.com/kladhest-se/BrokkrMedia.git src &&
cd src &&
sudo env GOTOOLCHAIN=auto CGO_ENABLED=0 go build -trimpath -o brokkrmedia . &&
sudo ./install.sh
```

The worker and control tool install in `/opt/brokkrmedia/bin` and use a private FFmpeg pair in `/opt/brokkrmedia/tools`. The installer keeps an existing pair there, copies a previous pair from `bin`, or downloads the [BtbN Linux x86-64 GPL build](https://github.com/BtbN/FFmpeg-Builds/releases/tag/latest) from the 8.1 series and checks its SHA-256 before extraction. It leaves system FFmpeg and Plex unchanged.

The installer keeps configuration and keys in `/var/lib/brokkrmedia` and links `/usr/local/sbin/brokkrmediactl` to the new tool.

### 2. Configure and check the encoders

The username is `admin`. Save the dashboard password and certificate fingerprint printed during installation.

```sh
sudoedit /var/lib/brokkrmedia/config.json
sudo /usr/local/sbin/brokkrmediactl check
```

- Set `Listen` to the host’s LAN IP and port, for example `192.168.1.20:8790`. Restrict access to trusted clients and administrators.
- For external sources, in `Roots.shared`, map each client library folder name to its Linux mount path. For example, map `media-video-tv` to `/mnt/media/media-video-tv`. Give the `brokkrmedia` user read access.
- Choose a data directory in **Settings → General** (default `/opt/brokkrmedia/data`). BrokkrMedia creates a persistent worker UUID folder containing `incoming`, `queue`, `working` and `finished/<client>`. See [shared storage](SETUP.md#worker-storage) for permissions and migration.
- Check for ffprobe, AAC, libx264 and libx265. VAAPI is optional. The check should report both binaries under `/opt/brokkrmedia/tools`. If either is missing, rerun `sudo ./install.sh` from the checkout while idle and restart the service. To install offline, supply both root-owned executables there before installation.

### 3. Start the service

```sh
sudo systemctl enable --now brokkrmedia
sudo systemctl status brokkrmedia --no-pager
```

Open `https://192.168.1.20:8790/` using your host’s address. Verify the self-signed certificate fingerprint before signing in. Create a [client key](API.md) and paste it into your client. Test one video before enabling automatic conversion.

## Dashboard updates

For an existing installation, run the checkout updater below once to install the systemd path watcher and build helper. Then open **Settings → Updates**. **Release** uses the latest published stable GitHub release. **Developer** uses the current commit on main. The browser remembers the channel. Checks and installations are manual. Switching channels can install an older version.

Check for updates and confirm the displayed revision. The builder checks the commit again, fetches the source from kladhest-se/BrokkrMedia and builds as the dedicated brokkrbuild user. Allow outbound HTTPS to GitHub and Go module and toolchain hosts. The worker finishes running jobs before it restarts. If startup fails the helper restores the previous executable. Configuration, media, FFmpeg and the source checkout are unchanged. Use the checkout updater for installer or service changes. Check progress in Updates or run `journalctl -u brokkrmedia-update.service`.

Dashboard updates follow dashboard sign-in settings. With sign-in off, anyone with network access to this dashboard can install either build. Restrict access to trusted users.

## Update from the checkout

Wait until the queue is idle. From any directory, run the updater on the Linux server.

```sh
/opt/brokkrmedia/src/update.sh
```

For a different Git checkout, pass its path as the first argument, for example `./update.sh /srv/brokkrmedia`. The script uses sudo when needed, pulls the current branch with fast-forward only, builds and installs the server, restarts the service, checks that it is active and runs `brokkrmediactl check`. It stops on the first failure. A restart interrupts running jobs.

[PlayArr](https://github.com/kladhest-se/PlayArr) and [PodArr](https://github.com/kladhest-se/PodArr) include optional integrations. Other clients can use the [HTTPS API](API.md).

[Setup](SETUP.md) · [API](API.md) · [Changelog](CHANGELOG.md) · [GPLv3](licence.md)

## Settings and history

Open **Settings** beside **Worker** for parallel jobs, conversion hours, dashboard access and password changes. Use the **Workers**, **Users** and **Security** tabs to open an editor on the right. Under **Users → Change password**, enter the current password and confirm a new one of at least 12 characters. Your browser stays signed in and other sessions end. Click outside the sidebar to discard an unsaved edit. Client pairings remain valid. For recovery, run `sudo brokkrmediactl admin` while the worker is idle.

- **Transcoding device** under Settings → Workers prefers a detected AMD card that passes the startup probe on the configured render node on new installations. Otherwise the new installation uses CPU veryfast. Upgrades preserve saved selections. Select a specific GPU here to enable hardware encoding. At startup the worker tests H.264 and HEVC on Linux render nodes (VAAPI, including AMD and Intel) and NVIDIA GPUs (NVENC, requires nvidia-smi and a compatible driver). Both checks must pass. A failed GPU encode or invalid GPU output triggers one CPU retry from the original source. Cancelled jobs do not retry. A missing or unavailable saved device at startup falls back to CPU. Restart after driver or card changes. Existing jobs keep their selected encoder.
- **AMD HEVC compatibility** applies automatically to AMD VAAPI jobs and benchmarks. At quality 23, targets are 9, 20.121, 25 and 30 Mbps for up to 720p, 1080p, 1440p and higher resolutions respectively. Other quality values scale the target by (35 − quality) / 12. The peak matches the target, with a two-second buffer and one-second keyframes. These targets can exceed the source bitrate. Check client size limits. Use full CPU verification and test representative files before unattended use.
- **CPU encoding preset** in the device editor applies to software H.264 and HEVC, CPU fallback, and new CPU benchmarks. The default is now veryfast. Choose fast for the previous setting. Faster presets can increase file size, so check the client output size policy.
- **Output verification** checks metadata and, by default, decodes all video and audio on the CPU before delivery. Under **Settings → Workers → Transcoding device**, choose full CPU, GPU video with CPU audio, quick CPU (first 30 seconds), or disabled. GPU verification retries the same output on CPU if hardware decoding fails. Quick checks can miss later errors. Disabled skips decoding while retaining metadata and transfer checks. Benchmarks always use full CPU verification. Decoder errors, including CABAC_MAX_BIN, prevent delivery. A failed CPU result ends the job. Verification adds time and cannot detect every visual artifact. Benchmark speeds exclude verification time.
- **Worker capacity** is available to paired clients through [GET /v1/status](API.md#worker-capacity). The worker ignores legacy PlexTokenFile settings. Library refreshes stay in PlayArr and PodArr.
- **Parallel jobs** sets a limit of 1–8 active requests, including scans. Start with one. Clients must submit overlapping requests to use more slots. Lowering the limit lets current jobs finish.
- **Dashboard access** requires sign-in by default. Use **Security → Dashboard sign-in** to change this without entering the password again. With sign-in off, anyone who can reach the dashboard can inspect paths and history, manage jobs and change worker limits. Restrict access to trusted devices. Anyone with dashboard access can also create, rotate or revoke client keys in open mode.
- **Jobs** combines running and pending work with recorded jobs. Search by filename or filter by status. Success means the worker sent the output. Check the client for library updates.
- **History** charts job counts, successful transfers, failures and bytes delivered over the last 1, 6, 12 or 24 hours, 7 days, or 1, 6 or 12 months. Each chart has 24 intervals. Hover, focus or tap a bar for its time and value.
- **Resource monitoring** records host CPU usage from Linux /proc/stat and per-device GPU activity using Linux gpu_busy_percent where available or NVIDIA nvidia-smi. These values measure general GPU activity and may differ from dedicated video engine usage. Six ten-second GPU snapshots are averaged each minute. Samples start after installation of this update and are retained for 366 days in SQLite. Charts include other applications such as Plex. Peak means the highest interval average. Missing samples appear as gaps.
- **Storage** keeps job history in SQLite. The first start imports saved activity and settings from `dashboard.json` into `/var/lib/brokkrmedia-ui/dashboard.sqlite` and leaves the JSON backup in place. History grows until removed. Stop the service before copying the database for backup.

## Performance test

Open **Worker → Performance test** when the queue is idle during conversion hours. Incoming jobs wait. Stop cancels the test. Results stay in memory until the next test or restart.

- **Generated video** tests 1080p H.264 and 4K HEVC at 30 fps with the worker's encoder settings.
- **Mapped folder** tests up to 30 seconds from a relative path such as `Show/episode.mkv`. Choose an SDR source that needs video encoding.
- **YouTube** fetches Linux x86-64 [yt-dlp](https://github.com/yt-dlp/yt-dlp/releases) and [Deno](https://github.com/denoland/deno/releases) into a private temporary directory, verifies both SHA-256 digests, reports their versions and uses the native yt-dlp downloader to fetch the full video-only stream of [Big Buck Bunny](https://www.youtube.com/watch?v=aqz-KE-bpKQ) in 4K SDR. AV1 is preferred, with VP9 as fallback. No global installation or browser cookies. The tools, sample and output are removed after the run. The temporary directory must allow execution. The download limit is 1 GiB. FFmpeg converts the first 30 seconds locally. If the download fails, the test stops. Select Generated video separately to test encoding offline.

Download time is separate. A speed of 1× keeps pace with the sample. Below 1× can still work for overnight queues. Compare a typical file with generated video before upgrading. Decoding, storage and frame rate can affect the difference. Tests do not verify Plex Direct Play.

## YouTube pacing

Repeated YouTube benchmarks wait two minutes after each download attempt. Set the delay to 0–3600 seconds in Settings → YouTube benchmark delay. Zero disables pacing. The timer is local to this process and resets on restart.


### Client API keys

Open **Clients → Add client**, enter a name and choose privileges. The key is visible immediately and works after saving. Expiration defaults to one year. Clear the date to disable expiry. All clients automatically use the server data directory. Any number of clients can use the same mapping with separate credentials. See the [API guide and runnable example](API.md).

Creating a client closes the drawer and copies the key when the browser permits clipboard access. Check the toast for the result. Reopen the client and choose **Show key** to reveal it on demand. Older keys remain valid but must be rotated once to enable reveal. Update the connecting application after rotation.

With sign-in disabled anyone who can reach the dashboard can reveal saved keys. Restrict dashboard access accordingly. The local service state stores encrypted secrets in client records and the wrapping key in `client-secrets.key`. Protect backups of both as credentials. Losing the wrapping key prevents reveal but does not stop authentication with existing keys.

### Connection and job logs

Open **Logs** to filter the latest 250 events by severity and client. **Clients → Last connected** shows the most recent authenticated API request, including background status checks. Both views reset on service restart. Follow the service journal with `journalctl -fu brokkrmedia` for live messages. Repeated status polls update the timestamp silently until five minutes of inactivity. **Test and save** logs a successful connection test and, when shared delivery is configured, a storage check. A test does not enqueue a conversion.

### Live performance

Overview samples host CPU and available GPU device counters every three seconds. These include other processes and may not reflect dedicated video engine activity. Missing sensors show as unavailable. Active encoding cards in Overview and Jobs report FFmpeg progress, source size, bytes written, encoder, elapsed time, video position, frame rate and speed. Speed, frame rate and estimated remaining time refer to the current pass. Finalization and delivery can take additional time. VAAPI and NVENC accelerate video encoding. Input hardware decoding and output verification have independent settings. A video encoder of `copy` means the video stream is preserved.


### Client reconnection

PlayArr 0.1-0080 and PodArr 0.1-0075 or later can reconnect after a client restart during encoding, verification or delivery. Earlier clients keep their original connection-bound behavior. Upgrade while idle. Keep BrokkrMedia running and the worker mapping unchanged until import succeeds.

Authenticated conversion requests opt in with a stable X-Brokkr-Attempt value. Repeating the same request reattaches to the existing job. Verified HTTPS output occupies local disk until acknowledged. Shared output remains in the finished folder. The client sends an authenticated POST to `/v1/jobs/attempt` with the same attempt and X-Brokkr-Action set to `ack` after import or `cancel` on explicit cancellation. The worker limits active and retained attempts to 256. Attempt tracking is in memory and does not survive worker restarts.
