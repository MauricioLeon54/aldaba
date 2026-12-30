package site

import (
	"context"
	"regexp"
	"sync"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/textlimit"
	"github.com/MauricioLeon54/aldaba/internal/timestamp"
)

const (
	deviceCheckTimeout   = 5 * time.Second
	maxDevicesPerAdapter = 32
)

// AdapterHealth is one configured adapter's devices at its last check.
type AdapterHealth struct {
	Name      string         `json:"name"`
	CheckedAt string         `json:"checkedAt"`
	Devices   []DeviceHealth `json:"devices"`
}

type DeviceHealth struct {
	ID        string `json:"id"`
	Reachable bool   `json:"reachable"`
	LatencyMs *int64 `json:"latencyMs,omitempty"`
	Status    string `json:"status,omitempty"`
}

// Check is the latest check of one configuration's devices, shared by telemetry and the LED. It
// says nothing about any other configuration.
type Check struct {
	Config   *Config
	Adapters []AdapterHealth
}

var deviceStatusPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// CheckServices asks every service about its devices at the same time, each within its own limit.
func CheckServices(ctx context.Context, services []ActiveService) []AdapterHealth {
	adapters := make([]AdapterHealth, len(services))
	var checks sync.WaitGroup
	for index, active := range services {
		checks.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, deviceCheckTimeout)
			defer cancel()
			reported := active.Service.Check(ctx)
			adapters[index] = AdapterHealth{Name: active.Adapter.Name, CheckedAt: timestamp.Format(time.Now()), Devices: boundDevices(reported)}
		})
	}
	checks.Wait()
	return adapters
}

// boundDevices keeps an adapter from filling telemetry, or from passing a device's own text along.
func boundDevices(reported []adapter.DeviceHealth) []DeviceHealth {
	devices := make([]DeviceHealth, 0, min(len(reported), maxDevicesPerAdapter))
	for _, device := range reported[:min(len(reported), maxDevicesPerAdapter)] {
		bounded := DeviceHealth{ID: textlimit.Truncate(device.ID, 64), Reachable: device.Reachable, Status: device.Status}
		if device.Status != "" && !deviceStatusPattern.MatchString(device.Status) {
			bounded.Status = "INVALID_STATUS"
		}
		if device.Reachable {
			latencyMs := device.Latency.Milliseconds()
			bounded.LatencyMs = &latencyMs
		}
		devices = append(devices, bounded)
	}
	return devices
}
