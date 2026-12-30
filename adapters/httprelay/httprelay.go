// Package httprelay is the adapter for one plain-HTTP service on the site's network: it relays a
// closed list of calls, each with a fixed method and path.
package httprelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"maps"

	"github.com/MauricioLeon54/aldaba/adapter"
)

// Call is the fixed HTTP shape of one operation.
type Call struct {
	Method string
	Path   string
	// Query builds the query string of a call that sends no body. It must refuse anything it does not
	// know, so a request can never add a parameter of its own. When nil, the request's body is sent byte
	// for byte: an amount written as a number reaches the device exactly as the server wrote it.
	Query func(body json.RawMessage) (url.Values, error)
}

// Result is what the device answered, whatever the status.
type Result struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

const (
	defaultTimeout = 15 * time.Second
	// maxResponseBytes bounds what a misbehaving device can make the box hold in memory.
	maxResponseBytes = 1 << 20
)

// A DNS name or an IP literal, nothing that could smuggle a scheme, a path or a user.
var hostPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// New returns an adapter that relays exactly these calls. Its settings are
// {"host": "192.168.1.100", "port": 80, "timeoutMs": 8000}; timeoutMs is optional.
func New(name string, calls map[string]Call) adapter.Adapter {
	return adapter.Adapter{
		Name:       name,
		Operations: slices.Sorted(maps.Keys(calls)),
		Configure: func(raw json.RawMessage, access adapter.Access) (adapter.Service, error) {
			var settings struct {
				Host      string `json:"host"`
				Port      int    `json:"port"`
				TimeoutMs *int   `json:"timeoutMs"`
			}
			if err := json.Unmarshal(raw, &settings); err != nil {
				return nil, errors.New("settings are not valid")
			}
			if net.ParseIP(settings.Host) == nil && !hostPattern.MatchString(settings.Host) {
				return nil, errors.New("host is not an IP address or a host name")
			}
			if settings.Port < 1 || settings.Port > 65535 {
				return nil, errors.New("port is out of range")
			}
			timeout := defaultTimeout
			if settings.TimeoutMs != nil {
				if *settings.TimeoutMs < 1 || *settings.TimeoutMs > 60_000 {
					return nil, errors.New("timeoutMs must be 1 to 60000")
				}
				timeout = time.Duration(*settings.TimeoutMs) * time.Millisecond
			}
			return &service{address: net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port)), timeout: timeout, calls: calls, access: access}, nil
		},
	}
}

type service struct {
	address string
	timeout time.Duration
	calls   map[string]Call
	access  adapter.Access
}

func (service *service) Handle(ctx context.Context, request adapter.Request) (any, error) {
	call, isKnown := service.calls[request.Operation]
	if !isKnown {
		return nil, fmt.Errorf("%w: unsupported operation", adapter.ErrRejected)
	}
	target := url.URL{Scheme: "http", Host: service.address, Path: call.Path}
	var body io.Reader = http.NoBody
	if call.Query != nil {
		query, err := call.Query(request.Body)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", adapter.ErrRejected, err)
		}
		target.RawQuery = query.Encode()
	} else {
		body = bytes.NewReader(request.Body)
	}

	ctx, cancel := context.WithTimeout(ctx, service.timeout)
	defer cancel()
	httpRequest, err := http.NewRequestWithContext(ctx, call.Method, target.String(), body)
	if err != nil {
		return nil, err
	}
	if call.Query == nil {
		httpRequest.Header.Set("Content-Type", "application/json")
	}
	if credentials := service.access.Credentials(); credentials != nil {
		// RFC 7617: a Basic user name cannot contain the colon that separates it from the password.
		if strings.Contains(credentials.Username, ":") {
			return nil, errors.New("the user name must not contain a colon")
		}
		httpRequest.SetBasicAuth(credentials.Username, credentials.Password)
	}

	// A fresh transport per call: no pool to a device we do not control, no proxy from the environment,
	// no silent retry on a reused connection, and never a redirect followed to another host.
	client := &http.Client{
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(httpRequest)
	if err != nil {
		// A url.Error quotes the whole URL; the cause alone says what failed.
		var urlError *url.Error
		if errors.As(err, &urlError) {
			err = urlError.Err
		}
		return nil, err
	}
	defer response.Body.Close()
	contents, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("the device answered %d but its body could not be read: %w", response.StatusCode, err)
	}
	if len(contents) > maxResponseBytes {
		return nil, fmt.Errorf("the device answered %d with more than %d bytes", response.StatusCode, maxResponseBytes)
	}
	return Result{Status: response.StatusCode, Body: string(contents)}, nil
}

// Check is a TCP connect: it proves the cable and the address without calling anything.
func (service *service) Check(ctx context.Context) []adapter.DeviceHealth {
	health := adapter.DeviceHealth{ID: "service"}
	startedAt := time.Now()
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", service.address)
	if err == nil {
		_ = connection.Close()
		health.Reachable, health.Latency = true, time.Since(startedAt)
	}
	return []adapter.DeviceHealth{health}
}
