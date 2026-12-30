package telemetry

import (
	"sync/atomic"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/request"
)

// Counters are the docs/contract.md §4 counters, since process start.
type Counters struct {
	Delivered     atomic.Int64
	Failed        atomic.Int64
	Rejected      atomic.Int64
	LastRequestAt atomic.Pointer[time.Time]
}

func (counters *Counters) Record(outcome string, at time.Time) {
	counters.LastRequestAt.Store(&at)
	switch outcome {
	case request.OutcomeDelivered:
		counters.Delivered.Add(1)
	case request.OutcomeRejected:
		counters.Rejected.Add(1)
	default:
		counters.Failed.Add(1)
	}
}
