// Package logring remembers the last log lines, for remote diagnostics.
package logring

import (
	"strings"
	"sync"
)

// Ring keeps the agent's last log lines for collectDiagnostics. slog writes one record per
// Write call, so one write is one line.
type Ring struct {
	mu       sync.Mutex
	capacity int
	entries  []string
}

func New(capacity int) *Ring {
	return &Ring{capacity: capacity}
}

func (ring *Ring) Write(line []byte) (int, error) {
	ring.mu.Lock()
	defer ring.mu.Unlock()
	ring.entries = append(ring.entries, strings.TrimRight(string(line), "\n"))
	if len(ring.entries) > ring.capacity {
		ring.entries = ring.entries[len(ring.entries)-ring.capacity:]
	}
	return len(line), nil
}

func (ring *Ring) Lines() []string {
	if ring == nil {
		return nil
	}
	ring.mu.Lock()
	defer ring.mu.Unlock()
	return append([]string(nil), ring.entries...)
}
