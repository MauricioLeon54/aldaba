package request

import (
	"sync"
)

const recentToKeep = 256

// Recent remembers the last request ids. MQTT QoS 1 may deliver a message twice, and running
// a payment or a print twice is worse than not answering the copy. In memory only.
type Recent struct {
	mu    sync.Mutex
	order []string
	seen  map[string]bool
}

// isNew records requestID and reports whether it had not been seen.
func (recent *Recent) IsNew(requestID string) bool {
	recent.mu.Lock()
	defer recent.mu.Unlock()
	if recent.seen[requestID] {
		return false
	}
	if recent.seen == nil {
		recent.seen = map[string]bool{}
	}
	recent.seen[requestID] = true
	recent.order = append(recent.order, requestID)
	if len(recent.order) > recentToKeep {
		delete(recent.seen, recent.order[0])
		recent.order = recent.order[1:]
	}
	return true
}
