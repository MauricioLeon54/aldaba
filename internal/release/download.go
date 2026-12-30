package release

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

const (
	MaxReleaseBytes      = 32 << 20
	releaseDownloadLimit = 5 * time.Minute
	// maxUpdateStarts is how many times a new binary may start without connecting before the guard
	// restores the previous one (docs/contract.md §6).
	maxUpdateStarts = 3
	updateConnectBy = 120 * time.Second
)

// download streams the artifact to destination, hashing as it goes and refusing more than
// maxBytes, and returns the SHA-256 digest.
func download(ctx context.Context, client *http.Client, rawURL string, destination string, maxBytes int64) ([]byte, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, errors.New("release url must be https")
	}
	ctx, cancel := context.WithTimeout(ctx, releaseDownloadLimit)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download: HTTP %d", response.StatusCode)
	}
	if response.ContentLength > maxBytes {
		return nil, fmt.Errorf("release is %d bytes, over the %d byte limit", response.ContentLength, maxBytes)
	}

	file, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	digest := sha256.New()
	written, err := io.Copy(io.MultiWriter(file, digest), io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	if written > maxBytes {
		return nil, fmt.Errorf("release is over the %d byte limit", maxBytes)
	}
	return digest.Sum(nil), file.Sync()
}

// NewHTTPClient downloads from S3 presigned URLs: HTTPS only, no proxy from the environment.
func NewHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(request *http.Request, _ []*http.Request) error {
			if request.URL.Scheme != "https" {
				return errors.New("redirect away from https refused")
			}
			return nil
		},
	}
}
