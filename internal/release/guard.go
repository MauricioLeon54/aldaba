package release

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/job"
)

// startupAction is what the guard decides at process start.
type startupAction int

const (
	startupNormal        startupAction = iota // no update in flight
	startupVerifyUpdate                       // this is the new binary: connect within the deadline
	startupRollBack                           // this is the new binary and it has had its chances
	startupReportFailure                      // this is the previous binary after a failed update
)

// decideStartup is the pure half of the start-up guard.
func decideStartup(state *UpdateState, runningVersion string) (startupAction, UpdateState) {
	if state == nil {
		return startupNormal, UpdateState{}
	}
	next := *state
	switch {
	case state.RolledBack:
		return startupReportFailure, next
	case state.Version != runningVersion:
		// The state was written but this binary is not the new one: the swap never happened.
		next.RolledBack = true
		next.Reason = fmt.Sprintf("version %s did not take effect; still running %s", state.Version, runningVersion)
		return startupReportFailure, next
	}
	next.Attempts++
	if next.Attempts > maxUpdateStarts {
		next.Reason = fmt.Sprintf("version %s started %d times without connecting", state.Version, maxUpdateStarts)
		return startupRollBack, next
	}
	return startupVerifyUpdate, next
}

// Guard is the start-up guard: it restores the previous binary when a new one cannot
// connect, so a bad release cannot strand a site for longer than updateConnectBy.
type Guard struct {
	StatePath  string
	BinaryPath string
	connectBy  time.Duration

	mu               sync.Mutex
	State            *UpdateState
	isArmed          bool
	hasConnected     bool
	isDeadlinePassed bool
	timer            *time.Timer
}

func (guard *Guard) previousBinaryPath() string { return guard.BinaryPath + ".prev" }

// start runs once, before anything connects. ErrRolledBack means the process must exit so procd
// starts the restored binary; onDeadline receives the same when the connect deadline passes.
func (guard *Guard) Start(runningVersion string, onDeadline func(error)) error {
	state, err := readUpdateState(guard.StatePath)
	if err != nil {
		return err
	}
	action, next := decideStartup(state, runningVersion)
	switch action {
	case startupNormal:
		return nil
	case startupReportFailure:
		guard.State = &next
		return writeUpdateState(guard.StatePath, next)
	case startupRollBack:
		return guard.rollBack(next)
	case startupVerifyUpdate:
		if err := writeUpdateState(guard.StatePath, next); err != nil {
			return err
		}
		guard.State = &next
		guard.isArmed = true
		connectBy := cmp.Or(guard.connectBy, updateConnectBy)
		guard.timer = time.AfterFunc(connectBy, func() {
			guard.mu.Lock()
			if guard.hasConnected {
				guard.mu.Unlock()
				return
			}
			guard.isDeadlinePassed = true
			failed := *guard.State
			failed.Reason = fmt.Sprintf("version %s did not connect within %d s", failed.Version, int(connectBy.Seconds()))
			guard.mu.Unlock()
			onDeadline(guard.rollBack(failed))
		})
		return nil
	}
	return fmt.Errorf("unhandled start-up action %d", action)
}

// ErrRolledBack tells main to exit so procd starts the restored binary.
var ErrRolledBack = errors.New("previous agent restored")

func (guard *Guard) rollBack(state UpdateState) error {
	if err := copyFileAtomic(guard.previousBinaryPath(), guard.BinaryPath, 0o755); err != nil {
		return fmt.Errorf("restore %s: %w", guard.previousBinaryPath(), err)
	}
	state.RolledBack = true
	if err := writeUpdateState(guard.StatePath, state); err != nil {
		return err
	}
	return ErrRolledBack
}

// pendingOutcome is the job status to publish once connected, if any. For the new binary,
// connecting is the proof: SUCCEEDED. For the previous one after a rollback: FAILED with the reason.
func (guard *Guard) PendingOutcome() (jobID string, update job.Update, hasOutcome bool) {
	if guard == nil {
		return "", job.Update{}, false
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	if guard.State == nil {
		return "", job.Update{}, false
	}
	if guard.isArmed {
		// Past the deadline the previous binary is already restored and this process is exiting.
		if guard.isDeadlinePassed {
			return "", job.Update{}, false
		}
		guard.hasConnected = true
		if guard.timer != nil {
			guard.timer.Stop()
		}
		return guard.State.JobID, job.Update{Status: job.Succeeded, StatusDetails: map[string]string{"version": guard.State.Version}}, true
	}
	return guard.State.JobID, job.Update{Status: job.Failed, StatusDetails: map[string]string{"version": guard.State.Version, "reason": guard.State.Reason}}, true
}

// outcomeReported clears the state once the broker has the job's final status.
func (guard *Guard) OutcomeReported() error {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.State = nil
	guard.isArmed = false
	if err := os.Remove(guard.StatePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// pendingJobID is the update job the guard will answer; the dispatcher must not run it again.
func (guard *Guard) PendingJobID() string {
	if guard == nil {
		return ""
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	if guard.State == nil {
		return ""
	}
	return guard.State.JobID
}
