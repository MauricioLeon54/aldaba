package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/MauricioLeon54/aldaba/internal/job"
	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

func (boxAgent *agent) requestNextJob(ctx context.Context) {
	if err := boxAgent.mqtt.PublishJSON(ctx, boxAgent.jobs.StartNext, struct{}{}); err != nil {
		boxAgent.logger.Error("box.job_start_next_failed", "message", err.Error())
	}
}

func (boxAgent *agent) handleJobMessage(ctx context.Context, topic string, payload []byte) {
	if boxAgent.jobs.IsRefusedUpdate(topic) {
		// The command ended, but its server will see it as still running.
		boxAgent.logger.Error("box.job_report_refused", "topic", topic, "response", textlimit.Truncate(string(payload), 256))
		return
	}
	switch topic {
	case boxAgent.jobs.NotifyNext:
		var message job.ExecutionMessage
		if err := json.Unmarshal(payload, &message); err == nil && message.Execution != nil {
			boxAgent.requestNextJob(ctx)
		}
	case boxAgent.jobs.StartNextAccepted:
		var message job.ExecutionMessage
		if err := json.Unmarshal(payload, &message); err != nil {
			boxAgent.logger.Error("box.job_malformed", "message", err.Error())
			return
		}
		if message.Execution != nil {
			boxAgent.runJob(ctx, *message.Execution)
		}
	case boxAgent.jobs.StartNextRejected:
		boxAgent.logger.Error("box.job_start_next_rejected", "response", textlimit.Truncate(string(payload), 256))
	}
}

// runJob executes one job and reports how it ended.
func (boxAgent *agent) runJob(ctx context.Context, execution job.Execution) {
	boxAgent.jobRunner.Mu.Lock()
	defer boxAgent.jobRunner.Mu.Unlock()
	if execution.JobID == "" || boxAgent.jobRunner.WasHandled(execution.JobID) || execution.JobID == boxAgent.updates.PendingJobID() {
		return
	}

	outcome := boxAgent.executeJob(ctx, execution)
	if outcome.IsReported {
		boxAgent.jobRunner.MarkHandled(execution.JobID)
		return
	}
	boxAgent.logger.Info("box.job_finished", "jobId", execution.JobID, "status", outcome.Update.Status)
	if err := boxAgent.reportJob(ctx, execution.JobID, outcome.Update); err != nil {
		// Not marked handled: the next start-next gets it again.
		boxAgent.logger.Error("box.job_report_failed", "jobId", execution.JobID, "message", err.Error())
		return
	}
	boxAgent.jobRunner.MarkHandled(execution.JobID)
	if outcome.ExitCode >= 0 {
		boxAgent.shutdown(outcome.ExitCode)
	}
}

// reportJob publishes one status, always in a form AWS accepts.
func (boxAgent *agent) reportJob(ctx context.Context, jobID string, update job.Update) error {
	return boxAgent.mqtt.PublishJSON(ctx, boxAgent.jobs.Update(jobID), update.Acceptable())
}

func (boxAgent *agent) executeJob(ctx context.Context, execution job.Execution) job.Outcome {
	document, err := job.ParseDocument(execution.JobDocument)
	if err != nil {
		boxAgent.logger.Warn("box.job_rejected", "jobId", execution.JobID, "message", err.Error())
		return job.Refused(err.Error())
	}
	boxAgent.logger.Info("box.job_started", "jobId", execution.JobID, "operation", string(document.Operation))

	switch document.Operation {
	case job.OperationRestartAgent:
		return job.Outcome{Update: job.Update{Status: job.Succeeded}, ExitCode: 0}
	case job.OperationReboot:
		return boxAgent.reboot(ctx, execution)
	case job.OperationCheckDevices:
		return boxAgent.checkDevices(ctx)
	case job.OperationCollectDiagnostics:
		return job.Finished(job.Succeeded, boxAgent.collectDiagnostics(ctx))
	case job.OperationUpdateAgent:
		return boxAgent.installer.Install(ctx, execution.JobID, document)
	case job.OperationOpenBreakGlass:
		return boxAgent.breakGlass.Open(ctx, execution, document)
	case job.OperationCloseBreakGlass:
		return boxAgent.breakGlass.Close()
	}
	return job.Refused("unsupported operation")
}

// reboot is two-phase: IN_PROGRESS with stage=rebooting before the reboot, SUCCEEDED from the
// next boot once it has reconnected and start-next hands the same execution back.
func (boxAgent *agent) reboot(ctx context.Context, execution job.Execution) job.Outcome {
	if execution.StatusDetails["stage"] == rebootingStage {
		details := map[string]string{}
		if uptimeSec := boxAgent.host.Snapshot().UptimeSec; uptimeSec != nil {
			details["uptimeSec"] = strconv.FormatInt(*uptimeSec, 10)
		}
		return job.Finished(job.Succeeded, details)
	}
	if err := boxAgent.reportJob(ctx, execution.JobID, job.Update{Status: job.InProgress, StatusDetails: map[string]string{"stage": rebootingStage}}); err != nil {
		return job.FailedBecause(fmt.Errorf("could not record the reboot before starting it: %w", err))
	}
	if _, err := boxAgent.runner.Run(ctx, "reboot"); err != nil {
		return job.FailedBecause(err)
	}
	// The box is going down; the next boot reports SUCCEEDED. Leave the execution IN_PROGRESS.
	return job.Finished(job.InProgress, map[string]string{"stage": rebootingStage})
}

// checkDevices reports one detail per adapter, with every device and what it answered.
func (boxAgent *agent) checkDevices(ctx context.Context) job.Outcome {
	check := boxAgent.checkSite(ctx)
	details := map[string]string{}
	for _, adapter := range check.Adapters {
		states := []string{}
		for _, device := range adapter.Devices {
			state := "unreachable"
			if device.Reachable {
				state = fmt.Sprintf("reachable in %d ms", *device.LatencyMs)
			}
			if device.Status != "" {
				state += " " + device.Status
			}
			states = append(states, device.ID+" "+state)
		}
		if len(states) > 0 {
			details[adapter.Name] = strings.Join(states, "; ")
		}
	}
	if len(details) == 0 {
		return job.FailedBecause(errors.New("no device is configured"))
	}
	return job.Finished(job.Succeeded, boundDiagnostics(details, job.MaxDetailBytes, maxDiagnosticsBytes))
}
