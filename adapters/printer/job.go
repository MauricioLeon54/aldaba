package printer

import "time"

// The states of a job. The last four are results: they never change.
const (
	stateQueued = "QUEUED"
	// stateSending is stored before the first byte leaves. A job found in it after a restart may have
	// printed, all of it or in part.
	stateSending   = "SENDING"
	stateCompleted = "COMPLETED"
	stateUncertain = "UNCERTAIN"
	stateNotSent   = "NOT_SENT"
	stateExpired   = "EXPIRED"
)

// job is one stored job. Its bytes are in a file beside it, deleted as soon as it finishes: a ticket
// can carry a customer's name.
type job struct {
	JobID     string `json:"jobId"`
	PrinterID string `json:"printerId"`
	Sequence  int64  `json:"sequence"`
	State     string `json:"state"`
	SizeBytes int    `json:"sizeBytes"`
	// BootID and ExpiresAt (time since that boot) are the deadline. The wall clock is not used: without
	// a battery it is wrong after a power cut, and an old ticket would print as if it were new.
	BootID     string        `json:"bootId"`
	ExpiresAt  time.Duration `json:"expiresAt"`
	Reason     string        `json:"reason,omitempty"`
	FinishedAt time.Time     `json:"finishedAt,omitzero"`
	IsReported bool          `json:"isReported,omitempty"`
}

func (job job) isWaiting() bool { return job.State == stateQueued || job.State == stateSending }
