#!/bin/sh
# Called by install.sh as root. Never execute downloaded binaries as root.
set -eu
prefix=/opt/brokkrmedia
tools=$prefix/tools
install -d -m 0755 "$tools"
if [ -x "$tools/ffmpeg" ] && [ -x "$tools/ffprobe" ]; then
    echo "Keeping FFmpeg and ffprobe in $tools"
    exit 0
fi

stage=$(mktemp -d "$tools/.install.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
cd "$stage"
if [ -f "$prefix/bin/ffmpeg" ] && [ -x "$prefix/bin/ffmpeg" ] &&
   [ -f "$prefix/bin/ffprobe" ] && [ -x "$prefix/bin/ffprobe" ]; then
    echo "Copying the existing private FFmpeg pair from $prefix/bin"
    install -m 0755 "$prefix/bin/ffmpeg" "$prefix/bin/ffprobe" .
else
    base=https://github.com/BtbN/FFmpeg-Builds/releases/download/latest
    archive=ffmpeg-n8.1-latest-linux64-gpl-8.1.tar.xz
    echo "Downloading $archive and verifying SHA-256"
    for file in checksums.sha256 "$archive"; do
        curl --proto '=https' --proto-redir '=https' -fsSL --retry 2 --max-time 300 "$base/$file" -o "$file"
    done
    awk -v file="$archive" '$2 == file || $2 == "*" file {print $1 "  " file}' checksums.sha256 > selected.sha256
    sha256sum -c selected.sha256
    for tool in ffmpeg ffprobe; do
        tar -xJOf "$archive" "${archive%.tar.xz}/bin/$tool" > "$tool"
        test -s "$tool"
        chmod 0755 "$tool"
    done
fi
# Both tools are staged before replacing an incomplete installation.
for tool in ffmpeg ffprobe; do
    mv -fT "$tool" "$tools/$tool"
done
