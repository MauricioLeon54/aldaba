package printer

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
)

// Run prints the waiting jobs, each printer on its own, and reports the results until ctx ends.
func (service *service) Run(ctx context.Context, emit adapter.Emit) error {
	service.mu.Lock()
	err := service.loadLocked()
	service.mu.Unlock()
	if err != nil {
		return err
	}
	var workers sync.WaitGroup
	for _, printer := range service.printers {
		workers.Go(func() { service.servePrinter(ctx, printer) })
	}
	workers.Go(func() { service.reportResults(ctx, emit) })
	workers.Wait()

	// From here another service may open the same directory.
	service.mu.Lock()
	service.isStopped = true
	service.mu.Unlock()
	return nil
}

func (service *service) servePrinter(ctx context.Context, printer *printer) {
	backoff := service.timing.firstBackoff
	for ctx.Err() == nil {
		next, nextDeadline := service.nextJob(printer.id)
		if next == nil {
			select {
			case <-ctx.Done():
			case <-printer.wake:
			}
			continue
		}
		err := service.print(ctx, printer, next)
		if err == nil {
			backoff = service.timing.firstBackoff
			continue
		}
		// Nothing left the box, so the job keeps its place. Wake up in time to expire whatever is due.
		service.access.Logger.Warn("print.printer_unavailable", "printerId", printer.id, "jobId", next.JobID, "message", err.Error())
		select {
		case <-ctx.Done():
		case <-time.After(min(backoff, max(nextDeadline, 0))):
		}
		backoff = min(backoff*2, service.timing.maxBackoff)
	}
}

// nextJob expires what is due and returns the oldest job left and the time to the next deadline.
func (service *service) nextJob(printerID string) (*job, time.Duration) {
	service.mu.Lock()
	defer service.mu.Unlock()
	uptime := service.boot().uptime
	var next *job
	var nextDeadline time.Duration
	for _, waiting := range service.store.inOrder(func(job *job) bool { return job.isWaiting() && job.PrinterID == printerID }) {
		left := waiting.ExpiresAt - uptime
		if left <= 0 {
			service.finishLocked(waiting, stateExpired, "the printer did not answer in time")
			continue
		}
		if next == nil {
			next, nextDeadline = waiting, left
		}
		nextDeadline = min(nextDeadline, left)
	}
	return next, nextDeadline
}

// print sends one job and finishes it. An error means that nothing left the box and the job still waits.
func (service *service) print(ctx context.Context, printer *printer, printed *job) error {
	data, err := os.ReadFile(service.store.dataPath(printed.JobID))
	if err != nil {
		service.finish(printed, stateNotSent, "the job's bytes could not be read")
		return nil
	}
	printer.line.Lock()
	defer printer.line.Unlock()
	connection, err := printer.connect(ctx)
	if err != nil {
		return err
	}
	defer connection.Close()

	if err := service.markSending(printed); err != nil {
		return fmt.Errorf("record the job before sending it: %w", err)
	}
	// Stopping lets the ticket in progress finish, within a limit, instead of cutting it in half.
	cut := make(chan struct{})
	release := context.AfterFunc(ctx, func() {
		select {
		case <-cut:
		case <-time.After(service.timing.stopGrace):
			_ = connection.Close()
		}
	})
	defer release()
	defer close(cut)

	written, err := writeAll(connection, data, service.timing.stall)
	if err == nil {
		err = awaitDelivery(connection, service.timing.stall)
	}
	switch {
	case err == nil:
		service.finish(printed, stateCompleted, "")
		hangUp(connection)
	case written == 0:
		if err := service.markQueued(printed); err != nil {
			service.finish(printed, stateNotSent, "nothing was sent and the job could not be kept")
			return nil
		}
		return err
	default:
		service.finish(printed, stateUncertain, describe(err))
	}
	return nil
}

func (service *service) finish(finished *job, state string, reason string) {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.finishLocked(finished, state, reason)
}

func (service *service) markSending(marked *job) error { return service.mark(marked, stateSending) }
func (service *service) markQueued(marked *job) error  { return service.mark(marked, stateQueued) }

func (service *service) mark(marked *job, state string) error {
	service.mu.Lock()
	defer service.mu.Unlock()
	next := *marked
	next.State = state
	if err := service.store.save(next); err != nil {
		return err
	}
	*marked = next
	return nil
}
