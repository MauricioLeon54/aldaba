package agent

import (
	"context"
	"errors"
	"log/slog"

	"github.com/MauricioLeon54/aldaba/internal/environment"
	"github.com/MauricioLeon54/aldaba/internal/release"
	"github.com/MauricioLeon54/aldaba/internal/version"
)

// reportPendingUpdate publishes the outcome the start-up guard holds, before anything else runs on
// a new connection, so start-next never hands a finished update back to be run again.
func (boxAgent *agent) reportPendingUpdate(ctx context.Context) {
	jobID, update, hasOutcome := boxAgent.updates.PendingOutcome()
	if !hasOutcome {
		return
	}
	if err := boxAgent.reportJob(ctx, jobID, update); err != nil {
		boxAgent.logger.Error("box.update_report_failed", "jobId", jobID, "message", err.Error())
		return
	}
	boxAgent.logger.Info("box.update_finished", "jobId", jobID, "status", update.Status, "reason", update.StatusDetails["reason"])
	if err := boxAgent.updates.OutcomeReported(); err != nil {
		boxAgent.logger.Error("box.update_state_cleanup_failed", "message", err.Error())
	}
}

// startUpdateGuard is the docs/contract.md §6 start-up guard, run before anything connects.
func startUpdateGuard(env environment.Settings, logger *slog.Logger, shutdown func(int)) (*release.Guard, error) {
	binaryPath, err := release.ResolveBinaryPath()
	if err != nil {
		return nil, err
	}
	guard := &release.Guard{StatePath: env.UpdateStatePath(), BinaryPath: binaryPath}
	err = guard.Start(version.Agent, func(err error) {
		if errors.Is(err, release.ErrRolledBack) {
			logger.Error("box.update_rolled_back", "message", "not connected in time, restarting into the previous agent")
			shutdown(1)
			return
		}
		logger.Error("box.update_rollback_failed", "message", err.Error())
	})
	return guard, err
}
