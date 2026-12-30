// Package breakglass opens a short emergency shell on the box through AWS IoT Secure Tunneling. Nothing
// ever listens outside the box itself.
package breakglass

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/job"
	"github.com/MauricioLeon54/aldaba/internal/tunnel"
	"github.com/MauricioLeon54/aldaba/profile"
)

// docs/contract.md §8: break-glass access through AWS IoT Secure Tunneling. A session needs both a valid
// openBreakGlass job and the destination token IoT Core publishes on tunnels/notify; only then is a
// loopback-only dropbear started and the tunnel relayed to it. One session at a time.
const (
	breakGlassServiceID   = "SSH"
	maxBreakGlassDuration = 60 * time.Minute
	// breakGlassNotifyWait bounds how long an open job waits for its token. The server opens the
	// tunnel before it creates the job, so the token normally arrives first.
	breakGlassNotifyWait = 2 * time.Minute
	// breakGlassNotifyMaxAge: an unused token older than this is not used for a new job.
	breakGlassNotifyMaxAge = 10 * time.Minute
	maxNotifyBytes         = 8 * 1024
	maxPublicKeyBytes      = 1024
	breakGlassCloseTimeout = 10 * time.Second
	breakGlassOpeningStage = "opening"
)

var (
	tunnelIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,128}$`)
	// Session end reasons, logged and reported.
	errBreakGlassExpired = errors.New("expired")
	errBreakGlassClosed  = errors.New("closed by a closeBreakGlass job")
	errDropbearExited    = errors.New("dropbear exited")
)

// reportJob publishes one status of a job.
type reportJob func(ctx context.Context, jobID string, update job.Update) error

// Manager is the one session the box may have, and the latest tunnel token it was given.
type Manager struct {
	profile      profile.Profile
	serial       string
	agentVersion string
	logger       *slog.Logger
	report       reportJob

	mu            sync.Mutex
	notify        *tunnelNotify
	notifyArrived chan struct{}
	cancel        context.CancelCauseFunc
	sessionDone   chan struct{}
	sessions      sync.WaitGroup

	Paths    Paths
	listen   string
	starter  daemonStarter
	kill     func(pid int) error
	endpoint func(region string) (string, error)
	now      func() time.Time
}

func New(profile profile.Profile, serial string, agentVersion string, logger *slog.Logger, report reportJob) *Manager {
	return &Manager{
		profile:       profile,
		serial:        serial,
		agentVersion:  agentVersion,
		logger:        logger,
		report:        report,
		notifyArrived: make(chan struct{}, 1),
		Paths:         defaultPaths,
		listen:        breakGlassListenAddress,
		starter:       execStarter{},
		kill:          killProcess,
		endpoint:      func(region string) (string, error) { return tunnel.Endpoint(region, tunnel.ModeDestination) },
		now:           time.Now,
	}
}

func (glass *Manager) storeNotify(notify *tunnelNotify) {
	glass.mu.Lock()
	glass.notify = notify
	glass.mu.Unlock()
	select {
	case glass.notifyArrived <- struct{}{}:
	default:
	}
}

// takeNotify hands out the latest token once: a token can open a tunnel only once.
func (glass *Manager) takeNotify() *tunnelNotify {
	glass.mu.Lock()
	defer glass.mu.Unlock()
	notify := glass.notify
	glass.notify = nil
	if notify == nil || glass.now().Sub(notify.receivedAt) > breakGlassNotifyMaxAge {
		return nil
	}
	return notify
}

// cleanStale removes what a crashed agent may have left: a session dropbear, the session key and
// its symlink. Run at every start, before anything connects.
func (glass *Manager) CleanStale() {
	if err := killStaleDropbear(glass.Paths, glass.listen, glass.kill); err != nil {
		glass.logger.Error("box.break_glass_cleanup_failed", "message", err.Error())
	}
	if err := removeSessionKey(glass.Paths); err != nil {
		glass.logger.Error("box.break_glass_cleanup_failed", "message", err.Error())
	}
}

// wait returns once every session has torn down.
func (glass *Manager) Wait() {
	glass.sessions.Wait()
}

// handleNotify keeps the token IoT Core sends for the next session.
func (glass *Manager) HandleNotify(payload []byte) {
	notify, err := parseTunnelNotify(payload, glass.now())
	if err != nil {
		glass.logger.Warn("box.tunnel_notify_rejected", "message", err.Error())
		return
	}
	glass.logger.Info("box.tunnel_notify_received", "region", notify.region)
	glass.storeNotify(notify)
}

// open starts a session in the background. The job stays IN_PROGRESS until the tunnel is
// up (SUCCEEDED) or the attempt fails (FAILED); runSession reports either.
func (glass *Manager) Open(ctx context.Context, execution job.Execution, document job.Document) job.Outcome {
	if execution.StatusDetails["stage"] != "" {
		// Handed back after a restart: the token was used or lost with the process, and the session
		// with it. The operator opens a new one.
		return job.FailedBecause(errors.New("the agent restarted before the session was up"))
	}
	request, err := validateOpen(document, glass.now())
	if err != nil {
		return job.Finished(job.Rejected, map[string]string{"reason": err.Error()})
	}

	glass.mu.Lock()
	defer glass.mu.Unlock()
	if glass.cancel != nil {
		return job.Finished(job.Rejected, map[string]string{"reason": "a break-glass session is already open"})
	}
	if err := glass.report(ctx, execution.JobID, job.Update{Status: job.InProgress, StatusDetails: map[string]string{"stage": breakGlassOpeningStage}}); err != nil {
		return job.FailedBecause(fmt.Errorf("could not record the session before opening it: %w", err))
	}
	sessionCtx, cancelDeadline := context.WithDeadlineCause(ctx, request.expiresAt, errBreakGlassExpired)
	sessionCtx, cancel := context.WithCancelCause(sessionCtx)
	done := make(chan struct{})
	glass.cancel, glass.sessionDone = cancel, done
	glass.sessions.Add(1)
	go func() {
		defer glass.sessions.Done()
		defer close(done)
		defer cancelDeadline()
		defer cancel(nil)
		glass.runSession(sessionCtx, execution.JobID, request)
		glass.mu.Lock()
		glass.cancel, glass.sessionDone = nil, nil
		glass.mu.Unlock()
	}()
	return job.Outcome{ExitCode: -1, IsReported: true}
}

// close ends the session, if any, and returns once it has torn down.
func (glass *Manager) Close() job.Outcome {
	glass.mu.Lock()
	cancel, done := glass.cancel, glass.sessionDone
	glass.mu.Unlock()
	if cancel == nil {
		return job.Finished(job.Succeeded, map[string]string{"wasOpen": "false"})
	}
	cancel(errBreakGlassClosed)
	select {
	case <-done:
		return job.Finished(job.Succeeded, map[string]string{"wasOpen": "true"})
	case <-time.After(breakGlassCloseTimeout):
		return job.FailedBecause(errors.New("the session did not tear down in time"))
	}
}
