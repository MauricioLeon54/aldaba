// Package printer is the adapter for receipt, kitchen and label printers on the site's network. It
// sends finished bytes (ESC/POS, ZPL) to a printer's raw TCP port; it never draws anything.
//
// A job is stored before it is accepted, printed in order, and its result sent as an event. Whatever
// happens to the box, a job is never sent twice by itself: once a byte may have left, a job that did
// not finish is UNCERTAIN, and a person looks at the paper. The messages are docs/printing.md.
package printer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
)

const maxTimeToLive = time.Hour

// New returns the "printer" adapter. Its settings are
//
//	{"printers": [{"id": "kitchen", "host": "192.168.1.50", "port": 9100, "language": "escpos"}], "downloadHost": "bucket.s3.us-east-2.amazonaws.com"}
//
// port and language are optional, and so is downloadHost: without it only jobs carried in the message are
// accepted. The list may be empty, to discover the printers before configuring any.
func New() adapter.Adapter {
	return adapter.Adapter{Name: "printer", Operations: []string{"print", "discover"}, Configure: configure}
}

type service struct {
	access       adapter.Access
	downloadHost string
	downloader   *http.Client
	printers     map[string]*printer
	order        []string
	boot         func() bootClock
	timing       timing
	resultReady  chan struct{}
	search       search

	mu        sync.Mutex
	store     *store // nil until loaded
	isStopped bool
}

// printBody is the body of a print request. The bytes come either in data or from url.
type printBody struct {
	JobID     string `json:"jobId"`
	PrinterID string `json:"printerId"`
	// TTLSec is how long the job may wait for its printer. A duration and not a time, because the box
	// has no battery for its clock.
	TTLSec int    `json:"ttlSec"`
	Data   []byte `json:"data"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// accepted is the result of a print request. A job sent again answers with the state it already has.
type accepted struct {
	JobID string `json:"jobId"`
	State string `json:"state"`
}

func rejected(format string, arguments ...any) error {
	return fmt.Errorf("%w: %s", adapter.ErrRejected, fmt.Sprintf(format, arguments...))
}

func (service *service) Handle(ctx context.Context, request adapter.Request) (any, error) {
	if request.Operation == "discover" {
		return service.discover(ctx)
	}
	var body printBody
	decoder := json.NewDecoder(bytes.NewReader(request.Body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil {
		return nil, rejected("the job is not valid")
	}
	target := service.printers[body.PrinterID]
	timeToLive := time.Duration(min(max(body.TTLSec, 0), int(maxTimeToLive.Seconds())+1)) * time.Second
	switch {
	case !idPattern.MatchString(body.JobID):
		return nil, rejected("jobId is not valid")
	case target == nil:
		return nil, rejected("the printer is not configured")
	case timeToLive < time.Second || timeToLive > maxTimeToLive:
		return nil, rejected("ttlSec must be 1 to %d", int(maxTimeToLive.Seconds()))
	case (len(body.Data) > 0) == (body.URL != ""):
		return nil, rejected("a job carries either data or url")
	}

	if state, isKnown, err := service.stateOf(body.JobID); err != nil || isKnown {
		return accepted{JobID: body.JobID, State: state}, err
	}
	data := body.Data
	if body.URL != "" {
		var err error
		if data, err = service.download(ctx, body.URL, body.SHA256); err != nil {
			return nil, err
		}
	}
	state, err := service.add(job{JobID: body.JobID, PrinterID: body.PrinterID}, timeToLive, data)
	if err != nil {
		return nil, err
	}
	target.signal()
	return accepted{JobID: body.JobID, State: state}, nil
}
