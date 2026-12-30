package printer

import (
	"context"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
)

// result is the event sent when a job ends.
type result struct {
	JobID     string `json:"jobId"`
	PrinterID string `json:"printerId"`
	Result    string `json:"result"`
	Reason    string `json:"reason,omitempty"`
}

// reportResults sends every result until the broker has it, across disconnections and restarts.
func (service *service) reportResults(ctx context.Context, emit adapter.Emit) {
	for {
		service.mu.Lock()
		var pending []job
		for _, finished := range service.store.inOrder(func(job *job) bool { return !job.isWaiting() && !job.IsReported }) {
			pending = append(pending, *finished)
		}
		service.mu.Unlock()

		var retry <-chan time.Time
		for _, finished := range pending {
			if emit(ctx, "job-"+finished.JobID, finished.FinishedAt, result{JobID: finished.JobID, PrinterID: finished.PrinterID, Result: finished.State, Reason: finished.Reason}) != nil {
				retry = time.After(service.timing.eventRetry)
				break
			}
			service.markReported(finished.JobID)
		}
		select {
		case <-ctx.Done():
			return
		case <-retry:
		case <-service.resultReady:
		}
	}
}

func (service *service) markReported(jobID string) {
	service.mu.Lock()
	defer service.mu.Unlock()
	reported := service.store.jobs[jobID]
	if reported == nil {
		return
	}
	reported.IsReported = true
	if err := service.store.save(*reported); err != nil {
		// Sent again after a restart, with the same event id.
		service.access.Logger.Warn("print.report_not_stored", "jobId", jobID, "message", err.Error())
	}
	service.forgetOldLocked()
}
