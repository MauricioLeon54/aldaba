package breakglass

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/job"
	"github.com/MauricioLeon54/aldaba/internal/tunnel"
)

// runSession opens, serves and tears down one session. Whatever ends it — expiry, the
// tunnel closing, closeBreakGlass, dropbear exiting, the agent stopping — the teardown is the same:
// dropbear stopped, tunnel closed, key removed.
func (glass *Manager) runSession(ctx context.Context, jobID string, request openRequest) {
	logger := glass.logger.With("jobId", jobID, "tunnelId", request.tunnelID)
	fail := func(err error) {
		if cause := context.Cause(ctx); cause != nil {
			err = fmt.Errorf("%w: %w", err, cause)
		}
		logger.Error("box.break_glass_failed", "message", err.Error())
		if reportErr := glass.report(context.WithoutCancel(ctx), jobID, job.FailedBecause(err).Update); reportErr != nil {
			logger.Error("box.job_report_failed", "message", reportErr.Error())
		}
	}

	notify, err := glass.awaitNotify(ctx)
	if err != nil {
		fail(err)
		return
	}
	defer func() {
		if err := removeSessionKey(glass.Paths); err != nil {
			logger.Error("box.break_glass_cleanup_failed", "message", err.Error())
		}
	}()
	if err := installSessionKey(glass.Paths, request.publicKey); err != nil {
		fail(fmt.Errorf("install the session key: %w", err))
		return
	}
	if err := WriteSessionNotice(glass.Paths, glass.buildSessionNotice(request)); err != nil {
		// Only the login notice: the session works without it.
		logger.Warn("box.break_glass_notice_failed", "message", err.Error())
	}
	daemon, err := glass.startDropbear(logger)
	if err != nil {
		fail(err)
		return
	}
	defer daemon.stop()

	endpoint, err := glass.endpoint(notify.region)
	if err != nil {
		fail(err)
		return
	}
	conn, err := tunnel.Dial(ctx, endpoint, string(notify.token))
	if err != nil {
		fail(err)
		return
	}
	defer conn.Close()
	details := map[string]string{"tunnelId": request.tunnelID, "expiresAt": request.expiresAt.UTC().Format(time.RFC3339)}
	if err := glass.report(ctx, jobID, job.Update{Status: job.Succeeded, StatusDetails: details}); err != nil {
		logger.Error("box.job_report_failed", "message", err.Error())
	}
	logger.Info("box.break_glass_opened", "expiresAt", details["expiresAt"])

	serveCtx, stopServing := context.WithCancelCause(ctx)
	defer stopServing(nil)
	go func() {
		select {
		case <-daemon.exited():
			stopServing(errDropbearExited)
		case <-serveCtx.Done():
		}
	}()
	dialLocal := func(dialCtx context.Context) (net.Conn, error) {
		return (&net.Dialer{Timeout: dropbearStartTimeout}).DialContext(dialCtx, "tcp", glass.listen)
	}
	err = tunnel.ServeDestination(serveCtx, conn, breakGlassServiceID, dialLocal, logger)
	reason := "tunnel closed"
	if cause := context.Cause(serveCtx); cause != nil {
		reason = cause.Error()
	} else if err != nil {
		reason = err.Error()
	}
	logger.Info("box.break_glass_closed", "reason", reason)
}

func (glass *Manager) buildSessionNotice(request openRequest) SessionNotice {
	return SessionNotice{Profile: glass.profile, Serial: glass.serial, AgentVersion: glass.agentVersion, TunnelID: request.tunnelID, ExpiresAt: request.expiresAt}
}

// awaitNotify returns the tunnel token, waiting for it at most breakGlassNotifyWait.
func (glass *Manager) awaitNotify(ctx context.Context) (*tunnelNotify, error) {
	timeout := time.NewTimer(breakGlassNotifyWait)
	defer timeout.Stop()
	for {
		if notify := glass.takeNotify(); notify != nil {
			return notify, nil
		}
		select {
		case <-glass.notifyArrived:
		case <-timeout.C:
			return nil, fmt.Errorf("no tunnel notification within %s", breakGlassNotifyWait)
		case <-ctx.Done():
			return nil, errors.New("ended before the tunnel token arrived")
		}
	}
}

// startDropbear starts the session's dropbear and returns once it listens on loopback.
func (glass *Manager) startDropbear(logger *slog.Logger) (runningDaemon, error) {
	args, err := buildDropbearArgs(glass.listen, glass.Paths.hostKeyDir)
	if err != nil {
		return nil, err
	}
	daemon, err := glass.starter.Start("dropbear", args, logger)
	if err != nil {
		return nil, fmt.Errorf("start dropbear: %w", err)
	}
	if err := os.WriteFile(glass.Paths.pidFile(), []byte(strconv.Itoa(daemon.pid())), 0o600); err != nil {
		daemon.stop()
		return nil, fmt.Errorf("write the dropbear pid file: %w", err)
	}
	if err := waitForListener(glass.listen, daemon, dropbearStartTimeout); err != nil {
		daemon.stop()
		return nil, err
	}
	return daemon, nil
}
