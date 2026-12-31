package printer

import (
	"context"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
)

const (
	connectTimeout = 5 * time.Second
	hangUpTimeout  = 500 * time.Millisecond
)

type printer struct {
	id      string
	address string
	wake    chan struct{}
	// line is held while a connection is open: most printers take one at a time, so a health check
	// during a job could make the job fail.
	line        sync.Mutex
	isReachable atomic.Bool
	latency     atomic.Int64
	language    language
	// status is what the printer last said is wrong with it, a string.
	status atomic.Value
}

func newPrinter(id string, address string, language language) *printer {
	created := &printer{id: id, address: address, language: language, wake: make(chan struct{}, 1)}
	created.status.Store("")
	return created
}

func (printer *printer) signal() { signal(printer.wake) }

func signal(channel chan struct{}) {
	select {
	case channel <- struct{}{}:
	default:
	}
}

// Check connects to every printer at the same time. One that is busy keeps its last known state.
func (service *service) Check(ctx context.Context) []adapter.DeviceHealth {
	devices := make([]adapter.DeviceHealth, len(service.order))
	var checks sync.WaitGroup
	for index, id := range service.order {
		checks.Go(func() {
			printer := service.printers[id]
			if printer.line.TryLock() {
				if connection, err := printer.connect(ctx); err == nil {
					printer.status.Store(printer.ask(connection))
					hangUp(connection)
				} else {
					printer.status.Store("")
				}
				printer.line.Unlock()
			}
			devices[index] = adapter.DeviceHealth{ID: id, Reachable: printer.isReachable.Load(), Latency: time.Duration(printer.latency.Load()), Status: printer.status.Load().(string)}
		})
	}
	checks.Wait()
	return devices
}

// connect records whether the printer answered. The caller holds line.
func (printer *printer) connect(ctx context.Context) (*net.TCPConn, error) {
	startedAt := time.Now()
	connection, err := (&net.Dialer{Timeout: connectTimeout}).DialContext(ctx, "tcp", printer.address)
	printer.isReachable.Store(err == nil)
	if err != nil {
		return nil, err
	}
	printer.latency.Store(int64(time.Since(startedAt)))
	return connection.(*net.TCPConn), nil
}

// hangUp closes and gives the printer a moment to close too. Many take one connection at a time and
// refuse the next one while they are still ending the last. The caller holds line.
func hangUp(connection *net.TCPConn) {
	if connection.CloseWrite() == nil && connection.SetReadDeadline(time.Now().Add(hangUpTimeout)) == nil {
		_, _ = io.Copy(io.Discard, connection)
	}
	_ = connection.Close()
}
