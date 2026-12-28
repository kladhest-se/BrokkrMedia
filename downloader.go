package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const latestRelease = "https://api.github.com/repos/yt-dlp/yt-dlp/releases/latest"

const denoRelease = "https://api.github.com/repos/denoland/deno/releases/latest"
const denoAsset = "deno-x86_64-unknown-linux-gnu.zip"

func fetchTool(ctx context.Context, dir string, client *http.Client) (string, error) {
	return fetchAsset(ctx, dir, client, latestRelease, "yt-dlp_linux", "yt-dlp")
}
func fetchAsset(ctx context.Context, dir string, client *http.Client, releaseURL, asset, name string) (string, error) {
	get := func(url string) (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return nil, fmt.Errorf("GitHub returned HTTP %d", resp.StatusCode)
		}
		return resp.Body, nil
	}
	metadata, err := get(releaseURL)
	if err != nil {
		return "", err
	}
	defer metadata.Close()
	var release struct {
		Assets []struct {
			Name, Digest string
			URL          string `json:"browser_download_url"`
		}
	}
	if err = json.NewDecoder(io.LimitReader(metadata, 2<<20)).Decode(&release); err != nil {
		return "", err
	}
	prefix := strings.TrimSuffix(strings.Replace(releaseURL, "https://api.github.com/repos/", "https://github.com/", 1), "latest") + "download/"
	for _, a := range release.Assets {
		if a.Name != asset || !strings.HasPrefix(a.URL, prefix) || !strings.HasSuffix(a.URL, "/"+asset) {
			continue
		}
		body, err := get(a.URL)
		if err != nil {
			return "", err
		}
		defer body.Close()
		path := filepath.Join(dir, name)
		out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", err
		}
		hash := sha256.New()
		const limit = 100 << 20
		n, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(body, limit+1))
		closeErr := out.Close()
		if err != nil || closeErr != nil || n == 0 || n > limit || a.Digest != fmt.Sprintf("sha256:%x", hash.Sum(nil)) {
			return "", fmt.Errorf("invalid release download")
		}
		if asset == denoAsset {
			return extractDeno(path)
		}
		return path, os.Chmod(path, 0700)
	}
	return "", fmt.Errorf("Linux release missing")
}

func extractDeno(path string) (string, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return "", err
	}
	defer archive.Close()
	for _, file := range archive.File {
		if file.Name != "deno" || !file.Mode().IsRegular() || file.UncompressedSize64 == 0 || file.UncompressedSize64 > 384<<20 {
			continue
		}
		in, err := file.Open()
		if err != nil {
			return "", err
		}
		defer in.Close()
		target := filepath.Join(filepath.Dir(path), "deno")
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", err
		}
		n, e := io.Copy(out, io.LimitReader(in, int64(file.UncompressedSize64)+1))
		closeErr := out.Close()
		if e != nil || closeErr != nil || uint64(n) != file.UncompressedSize64 {
			return "", fmt.Errorf("invalid Deno archive")
		}
		return target, os.Chmod(target, 0700)
	}
	return "", fmt.Errorf("Deno binary missing")
}

func toolVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = append(os.Environ(), "TMPDIR="+filepath.Dir(path), "HOME="+filepath.Dir(path))
	data, err := cmd.Output()
	line, _, _ := strings.Cut(string(data), "\n")
	return strings.TrimSpace(line), err
}

func testTool(ctx context.Context) (string, func(), error) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return "", nil, fmt.Errorf("requires Linux x86-64")
	}
	dir, err := os.MkdirTemp("", "brokkr-tool-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	client := &http.Client{Timeout: 90 * time.Second, CheckRedirect: releaseRedirect}
	tool, err := fetchTool(ctx, dir, client)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return tool, cleanup, nil
}

func releaseRedirect(r *http.Request, via []*http.Request) error {
	if r.URL.Scheme != "https" || len(via) > 5 {
		return fmt.Errorf("invalid redirect")
	}
	return nil
}
