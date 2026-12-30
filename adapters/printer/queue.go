package printer

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/atomicfile"
)

const (
	// maxJobBytes fits a long ticket with a full-width logo many times over.
	maxJobBytes          = 2 << 20
	maxWaitingPerPrinter = 100
	maxWaitingBytes      = 64 << 20
)

// loadLocked opens the store once and settles what a restart left behind.
func (service *service) loadLocked() error {
	if service.isStopped {
		return errors.New("the printers are being reconfigured, send the job again")
	}
	if service.store != nil {
		return nil
	}
	opened, err := openStore(service.access.DataDir)
	if err != nil {
		return fmt.Errorf("open the print queue: %w", err)
	}
	service.store = opened
	now := service.boot()
	for _, job := range opened.inOrder((*job).isWaiting) {
		switch {
		case job.State == stateSending:
			service.finishLocked(job, stateUncertain, "the box restarted while printing")
		case service.printers[job.PrinterID] == nil:
			service.finishLocked(job, stateNotSent, "the printer was removed")
		case job.BootID == "" || job.BootID != now.bootID:
			// Nobody knows how long the power was out. The server does, and can send it again.
			service.finishLocked(job, stateNotSent, "the box lost power or was restarted")
		}
	}
	return nil
}

func (service *service) stateOf(jobID string) (state string, isKnown bool, err error) {
	service.mu.Lock()
	defer service.mu.Unlock()
	if err := service.loadLocked(); err != nil {
		return "", false, err
	}
	if known := service.store.jobs[jobID]; known != nil {
		return known.State, true, nil
	}
	return "", false, nil
}

// add stores a job. Once it returns without an error the job will end in exactly one result.
func (service *service) add(added job, timeToLive time.Duration, data []byte) (string, error) {
	service.mu.Lock()
	defer service.mu.Unlock()
	if err := service.loadLocked(); err != nil {
		return "", err
	}
	if known := service.store.jobs[added.JobID]; known != nil {
		return known.State, nil
	}
	if len(data) == 0 || len(data) > maxJobBytes {
		return "", rejected("a job must be 1 to %d bytes", maxJobBytes)
	}
	waitingBytes, waitingHere := len(data), 0
	for _, job := range service.store.jobs {
		if job.isWaiting() {
			waitingBytes += job.SizeBytes
			if job.PrinterID == added.PrinterID {
				waitingHere++
			}
		}
	}
	if waitingHere >= maxWaitingPerPrinter || waitingBytes > maxWaitingBytes {
		return "", rejected("too many jobs are waiting")
	}

	now := service.boot()
	added.State, added.SizeBytes = stateQueued, len(data)
	added.BootID, added.ExpiresAt = now.bootID, now.uptime+timeToLive
	added.Sequence = service.store.lastSequence + 1
	// The bytes first: a stored job always has them.
	if err := atomicfile.Write(service.store.dataPath(added.JobID), data, 0o600); err != nil {
		return "", fmt.Errorf("store the job: %w", err)
	}
	if err := service.store.save(added); err != nil {
		_ = os.Remove(service.store.dataPath(added.JobID))
		return "", fmt.Errorf("store the job: %w", err)
	}
	service.store.lastSequence = added.Sequence
	service.store.jobs[added.JobID] = &added
	return added.State, nil
}

// finishLocked gives a job its result. If storing it fails, a restart finds the job as it was before:
// SENDING becomes UNCERTAIN, never a second print.
func (service *service) finishLocked(finished *job, state string, reason string) {
	finished.State, finished.Reason, finished.FinishedAt = state, reason, time.Now().UTC()
	if err := service.store.save(*finished); err != nil {
		service.access.Logger.Error("print.result_not_stored", "jobId", finished.JobID, "message", err.Error())
	}
	_ = os.Remove(service.store.dataPath(finished.JobID))
	service.access.Logger.Info("print.finished", "jobId", finished.JobID, "printerId", finished.PrinterID, "result", state, "reason", reason)
	service.forgetOldLocked()
	signal(service.resultReady)
}

// forgetOldLocked drops the oldest results the server already has.
func (service *service) forgetOldLocked() {
	reported := service.store.inOrder(func(job *job) bool { return job.IsReported })
	for _, old := range reported[:max(0, len(reported)-maxFinishedJobs)] {
		if os.Remove(service.store.path(old.JobID)) == nil {
			delete(service.store.jobs, old.JobID)
		}
	}
}
