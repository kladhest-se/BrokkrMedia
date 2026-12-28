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
- In `Roots`, map each NAS share name to its Linux mount path. For example, map `media-video-tv` to `/mnt/nas/media-video-tv`. Give the `brokkrmedia` user read access.
- Check for ffprobe, AAC, libx264 and libx265. VAAPI is optional. The check should report both binaries under `/opt/brokkrmedia/tools`. If either is missing, rerun `sudo ./install.sh` from the checkout while idle and restart the service. To install offline, supply both root-owned executables there before installation.

### 3. Start the service

```sh
sudo systemctl enable --now brokkrmedia
sudo systemctl status brokkrmedia --no-pager
```

Open `https://192.168.1.20:8790/` using your host’s address. Verify the self-signed certificate fingerprint before signing in. In PlayArr or PodArr, open **Settings → Connections → BrokkrMedia**, connect and approve the request in the dashboard. Test one video before enabling automatic conversion.

## Update from the checkout

Wait until the queue is idle. If your existing checkout is elsewhere, substitute its path below. Run the following to keep your configuration and pairings.

```sh
cd /opt/brokkrmedia/src &&
sudo git pull --ff-only &&
sudo env GOTOOLCHAIN=auto CGO_ENABLED=0 go build -trimpath -o brokkrmedia . &&
sudo ./install.sh &&
sudo systemctl restart brokkrmedia &&
sudo /usr/local/sbin/brokkrmediactl check
```

[PlayArr](https://github.com/kladhest-se/PlayArr) and [PodArr](https://github.com/kladhest-se/PodArr) include optional integrations. Other clients can use the [HTTPS API](API.md).

[Setup](SETUP.md) · [API](API.md) · [Changelog](CHANGELOG.md) · [GPLv3](licence.md)

## Settings and history

Open **Settings** beside **Worker** for parallel jobs, conversion hours, dashboard access and password changes. Use the **Workers**, **Users** and **Security** tabs to open an editor on the right. Under **Users → Change password**, enter the current password and confirm a new one of at least 12 characters. All dashboard sessions end. Client pairings remain valid. For recovery, run `sudo brokkrmediactl admin` while the worker is idle.

- **Parallel jobs** sets a limit of 1–8 active requests, including scans. Start with one. Clients must submit overlapping requests to use more slots. Lowering the limit lets current jobs finish.
- **Dashboard access** requires sign-in by default. Use **Security → Dashboard sign-in** to change this without entering the password again. With sign-in off, anyone who can reach the dashboard can inspect paths and history, manage jobs and change worker limits. Restrict access to trusted devices. HTTPS, client credentials and password confirmation for new registrations remain active.
- **History** shows recorded jobs, transfers, failures and delivered bytes. The first start imports saved activity and settings from `dashboard.json` into `/var/lib/brokkrmedia-ui/dashboard.sqlite` and leaves the JSON backup in place. History grows until removed. Stop the service before copying the database for backup.

## Performance test

Open **Worker → Performance test** when the queue is idle during conversion hours. Incoming jobs wait. Stop cancels the test. Results stay in memory until the next test or restart.

- **Generated video** tests 1080p H.264 and 4K HEVC at 30 fps with the worker's encoder settings.
- **Mapped folder** tests up to 30 seconds from a relative path such as `Show/episode.mkv`. Choose an SDR source that needs video encoding.
- **YouTube** fetches Linux x86-64 [yt-dlp](https://github.com/yt-dlp/yt-dlp/releases) and [Deno](https://github.com/denoland/deno/releases) into a private temporary directory, verifies both SHA-256 digests, reports their versions and requests 30 seconds of [Big Buck Bunny](https://www.youtube.com/watch?v=aqz-KE-bpKQ) in 4K SDR. AV1 is preferred, with VP9 as fallback. No global installation or browser cookies. The tools, sample and output are removed after the run. The temporary directory must allow execution. If FFmpeg cannot fetch the clip, yt-dlp retries with a native 4K video-only download of up to 1 GiB. The benchmark measures the first 30 seconds. If the download fails, a generated 4K 30 fps test measures encoding only. Use a mapped file to include decoding.

Download time is separate. A speed of 1× keeps pace with the sample. Below 1× can still work for overnight queues. Compare a typical file with generated video before upgrading. Decoding, storage and frame rate can affect the difference. Tests do not verify Plex Direct Play.
