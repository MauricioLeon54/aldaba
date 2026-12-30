package printer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// download fetches a job too large for a message. Only from the host the configuration names, so a
// request can never point the box anywhere else.
func (service *service) download(ctx context.Context, rawURL string, wantSHA256 string) ([]byte, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || service.downloadHost == "" || !strings.EqualFold(parsed.Host, service.downloadHost) {
		return nil, rejected("url must be https on the configured download host")
	}
	if !sha256Pattern.MatchString(wantSHA256) {
		return nil, rejected("url needs a sha256")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, rejected("url is not valid")
	}
	response, err := service.downloader.Do(request)
	if err != nil {
		// A url.Error quotes the link, which is itself the permission to read the ticket.
		var urlError *url.Error
		if errors.As(err, &urlError) {
			err = urlError.Err
		}
		return nil, fmt.Errorf("download the job: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download the job: HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxJobBytes+1))
	if err != nil {
		return nil, fmt.Errorf("download the job: %w", err)
	}
	if digest := sha256.Sum256(data); hex.EncodeToString(digest[:]) != wantSHA256 {
		return nil, errors.New("the downloaded job does not match its sha256")
	}
	return data, nil
}
