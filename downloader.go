package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const latestRelease = "https://api.github.com/repos/yt-dlp/yt-dlp/releases/latest"

func fetchTool(ctx context.Context, dir string, client *http.Client) (string, error) {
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
	metadata, err := get(latestRelease)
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
	for _, a := range release.Assets {
		if a.Name != "yt-dlp_linux" || !strings.HasPrefix(a.URL, "https://github.com/yt-dlp/yt-dlp/releases/download/") || !strings.HasSuffix(a.URL, "/yt-dlp_linux") {
			continue
		}
		body, err := get(a.URL)
		if err != nil {
			return "", err
		}
		defer body.Close()
		path := filepath.Join(dir, "yt-dlp")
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
		return path, os.Chmod(path, 0700)
	}
	return "", fmt.Errorf("Linux release missing")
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
	client := &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 5 {
			return fmt.Errorf("invalid redirect")
		}
		return nil
	}}
	tool, err := fetchTool(ctx, dir, client)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return tool, cleanup, nil
}
