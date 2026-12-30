package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Service is an adapter configured for one site.
type Service interface {
	// Handle runs one operation of the adapter's list. ctx carries the time limit. The result is sent
	// as JSON. Return ErrRejected (wrapped) when the body is not acceptable: nothing was attempted.
	// The core never repeats a call, because it cannot know whether repeating it is safe.
	Handle(ctx context.Context, request Request) (any, error)
	// Check reports whether each of the service's devices answers. It may be called before Run.
	Check(ctx context.Context) []DeviceHealth
}

// EventSource is a Service that also speaks first, such as one that reads a sensor on a schedule.
// Run works until ctx ends; if it returns earlier it is started again after a pause.
type EventSource interface {
	Run(ctx context.Context, emit Emit) error
}

// Emit sends one event. It returns once the broker has it, or an error when it could not be sent, so
// a source that must not lose anything can keep it and try again with the same eventID.
type Emit func(ctx context.Context, eventID string, occurredAt time.Time, payload any) error

// Request is one operation the server asked for.
type Request struct {
	ID        string
	Operation string
	Body      json.RawMessage
}

// DeviceHealth is one device's state as telemetry reports it. Status is a short code of the adapter's
// own, such as "OUT_OF_PAPER"; never free text from the device, and never anything secret.
type DeviceHealth struct {
	ID        string
	Reachable bool
	Latency   time.Duration
	Status    string
}

// ErrRejected marks a request the adapter refused without attempting anything.
var ErrRejected = errors.New("rejected")
