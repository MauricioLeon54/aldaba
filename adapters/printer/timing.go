package printer

import "time"

// timing is shortened by tests.
type timing struct {
	// stall is how long a printer may take without accepting anything more. One that ran out of paper
	// stops accepting.
	stall        time.Duration
	firstBackoff time.Duration
	maxBackoff   time.Duration
	eventRetry   time.Duration
	stopGrace    time.Duration
}

var defaultTiming = timing{stall: 30 * time.Second, firstBackoff: 2 * time.Second, maxBackoff: 15 * time.Second, eventRetry: 5 * time.Second, stopGrace: 8 * time.Second}
