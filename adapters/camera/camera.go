// Package camera is the adapter for network cameras: it takes one still picture when asked and uploads it.
// It never sends video, and a request can never say where a camera is: only which of the configured ones.
package camera

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
)

const (
	defaultPort    = 80
	maxCameras     = 32
	maxPhotoBytes  = 8 << 20
	photosAtOnce   = 4
	connectTimeout = 5 * time.Second
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,49}$`)

// New returns the "camera" adapter. Its settings are
//
//	{"cameras": [{"id": "dock-1", "host": "192.168.1.60", "port": 80, "path": "/ISAPI/Streaming/channels/101/picture"}], "uploadHost": "bucket.s3.us-east-2.amazonaws.com"}
//
// port is optional. path is the camera's own address for a still picture. The user and password are the
// adapter's credentials, the same for every camera of the site.
func New() adapter.Adapter {
	return adapter.Adapter{Name: "camera", Operations: []string{"takePhoto"}, Configure: configure}
}

type camera struct {
	id      string
	address string
	// target is the path and query of the still picture.
	target *url.URL
	// turn is held while a picture is being taken: cameras serve very few connections.
	turn chan struct{}
}

type service struct {
	access     adapter.Access
	cameras    map[string]*camera
	order      []string
	uploadHost string
	client     *http.Client
	// slots bounds the pictures held in memory.
	slots chan struct{}
}

func configure(raw json.RawMessage, access adapter.Access) (adapter.Service, error) {
	var settings struct {
		Cameras []struct {
			ID   string `json:"id"`
			Host string `json:"host"`
			Port int    `json:"port"`
			Path string `json:"path"`
		} `json:"cameras"`
		UploadHost string `json:"uploadHost"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, errors.New("settings are not valid")
	}
	if len(settings.Cameras) == 0 || len(settings.Cameras) > maxCameras {
		return nil, fmt.Errorf("cameras must list 1 to %d cameras", maxCameras)
	}
	if settings.UploadHost == "" {
		return nil, errors.New("uploadHost is missing")
	}
	created := &service{
		access:     access,
		cameras:    map[string]*camera{},
		uploadHost: settings.UploadHost,
		slots:      make(chan struct{}, photosAtOnce),
		// No proxy from the environment, no connection kept to a device we do not control, and never a
		// redirect followed to another host.
		client: &http.Client{
			Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	for _, configured := range settings.Cameras {
		if !idPattern.MatchString(configured.ID) || created.cameras[configured.ID] != nil {
			return nil, errors.New("a camera id is invalid or repeated")
		}
		ip := net.ParseIP(configured.Host)
		if ip == nil || !ip.IsPrivate() {
			return nil, fmt.Errorf("camera %s: host must be a private IP address", configured.ID)
		}
		port := configured.Port
		if port == 0 {
			port = defaultPort
		}
		if port < 1 || port > 65535 {
			return nil, fmt.Errorf("camera %s: port is out of range", configured.ID)
		}
		target, err := url.ParseRequestURI(configured.Path)
		if err != nil || !strings.HasPrefix(configured.Path, "/") || strings.HasPrefix(configured.Path, "//") {
			return nil, fmt.Errorf("camera %s: path must start with /", configured.ID)
		}
		created.cameras[configured.ID] = &camera{id: configured.ID, address: net.JoinHostPort(ip.String(), strconv.Itoa(port)), target: target, turn: make(chan struct{}, 1)}
		created.order = append(created.order, configured.ID)
	}
	return created, nil
}

// photoBody is the body of a takePhoto request. uploadUrl is a signed link that accepts one PUT.
type photoBody struct {
	CameraID  string `json:"cameraId"`
	UploadURL string `json:"uploadUrl"`
}

// taken describes the uploaded picture, so the server can check what it received.
type taken struct {
	CameraID  string `json:"cameraId"`
	SizeBytes int    `json:"sizeBytes"`
	SHA256    string `json:"sha256"`
}

func rejected(message string) error { return fmt.Errorf("%w: %s", adapter.ErrRejected, message) }

// Handle takes the picture and uploads it. Asking again takes another one: the server decides.
func (service *service) Handle(ctx context.Context, request adapter.Request) (any, error) {
	var body photoBody
	decoder := json.NewDecoder(bytes.NewReader(request.Body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil {
		return nil, rejected("the request is not valid")
	}
	target := service.cameras[body.CameraID]
	if target == nil {
		return nil, rejected("the camera is not configured")
	}
	upload, err := url.Parse(body.UploadURL)
	if err != nil || upload.Scheme != "https" || upload.User != nil || !strings.EqualFold(upload.Host, service.uploadHost) {
		return nil, rejected("uploadUrl must be https on the configured upload host")
	}
	for _, turn := range []chan struct{}{target.turn, service.slots} {
		select {
		case turn <- struct{}{}:
			defer func() { <-turn }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	photo, err := service.take(ctx, target)
	if err != nil {
		return nil, err
	}
	if err := service.upload(ctx, body.UploadURL, photo); err != nil {
		return nil, err
	}
	digest := sha256.Sum256(photo)
	return taken{CameraID: target.id, SizeBytes: len(photo), SHA256: hex.EncodeToString(digest[:])}, nil
}

// Check is a TCP connect to every camera at the same time.
func (service *service) Check(ctx context.Context) []adapter.DeviceHealth {
	devices := make([]adapter.DeviceHealth, len(service.order))
	var checks sync.WaitGroup
	for index, id := range service.order {
		checks.Go(func() {
			startedAt := time.Now()
			devices[index] = adapter.DeviceHealth{ID: id}
			connection, err := (&net.Dialer{Timeout: connectTimeout}).DialContext(ctx, "tcp", service.cameras[id].address)
			if err != nil {
				return
			}
			_ = connection.Close()
			devices[index].Reachable, devices[index].Latency = true, time.Since(startedAt)
		})
	}
	checks.Wait()
	return devices
}
