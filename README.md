# BrokkrMedia

BrokkrMedia is a self-hosted video conversion service for Linux. It reads videos from shared storage and returns a verified MP4 to the requesting client. The client decides where to save it.

Manage submitted jobs, history and conversion hours in the password-protected HTTPS dashboard. Use HTTPS delivery or a shared finished folder.

## Getting started

1. Install FFmpeg and ffprobe on a Linux x86-64 host with access to your media.
2. Follow the [installation guide](SETUP.md) to configure the service and media folders.
3. Approve each client in the HTTPS dashboard and scan a sample video before converting it.

[PlayArr](https://github.com/kladhest-se/PlayArr) and [PodArr](https://github.com/kladhest-se/PodArr) include optional integrations. Other clients can use the [HTTPS API](API.md).

[Setup](SETUP.md) · [API](API.md) · [Changelog](CHANGELOG.md) · [GPLv3](licence.md)
