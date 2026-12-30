// Package job holds the remote commands a box accepts, as AWS IoT Jobs.
package job

import (
	"encoding/json"
)

// IoT Jobs execution statuses the agent reports (docs/contract.md §6).
const (
	InProgress = "IN_PROGRESS"
	Succeeded  = "SUCCEEDED"
	Failed     = "FAILED"
	Rejected   = "REJECTED"
)

const (
	MaxDetailBytes            = 1024
	recentlyHandledJobsToKeep = 16
)

type Execution struct {
	JobID         string            `json:"jobId"`
	Status        string            `json:"status"`
	StatusDetails map[string]string `json:"statusDetails"`
	JobDocument   json.RawMessage   `json:"jobDocument"`
}

// ExecutionMessage is both the notify-next and the start-next/accepted payload; execution is
// absent when there is nothing to do.
type ExecutionMessage struct {
	Execution *Execution `json:"execution"`
}

type Update struct {
	Status        string            `json:"status"`
	StatusDetails map[string]string `json:"statusDetails,omitempty"`
}
