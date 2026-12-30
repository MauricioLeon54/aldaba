package agent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/broker"
	"github.com/MauricioLeon54/aldaba/internal/command"
	"github.com/MauricioLeon54/aldaba/internal/environment"
	"github.com/MauricioLeon54/aldaba/internal/host"
	"github.com/MauricioLeon54/aldaba/internal/login"
	"github.com/MauricioLeon54/aldaba/internal/logring"
	"github.com/MauricioLeon54/aldaba/internal/registration"
	"github.com/MauricioLeon54/aldaba/internal/release"
	"github.com/MauricioLeon54/aldaba/internal/statuslight"
	"github.com/MauricioLeon54/aldaba/internal/version"
	"github.com/MauricioLeon54/aldaba/profile"
)

// run returns the process exit code. procd restarts the agent whatever the code; a non-zero one
// only makes the log clearer.
func run(profile profile.Profile, adapters []adapter.Adapter, logger *slog.Logger, recentLog *logring.Ring) int {
	if err := errors.Join(profile.Validate(), adapter.Validate(adapters)); err != nil {
		logger.Error("box.profile_invalid", "message", err.Error())
		return 1
	}
	env, err := environment.Load(profile, os.Getenv, environment.ReadWanMACFromSysfs)
	if err != nil {
		logger.Error("box.config_invalid", "message", err.Error())
		return 1
	}
	logger.Info("box.starting", "agentVersion", version.Agent, "thingName", env.ThingName(), "isBench", env.IsBench())

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var exitCode atomic.Int32
	shutdown := func(code int) {
		exitCode.Store(int32(code))
		cancel()
	}

	updates, err := startUpdateGuard(env, logger, shutdown)
	if errors.Is(err, release.ErrRolledBack) {
		logger.Error("box.update_rolled_back", "message", "restarting into the previous agent")
		return 1
	}
	if err != nil {
		// A broken guard must not stop the box from working: log it and carry on.
		logger.Error("box.update_guard_failed", "message", err.Error())
	}

	if err := registration.EnsureIdentity(ctx, env, logger); err != nil {
		if ctx.Err() != nil {
			return int(exitCode.Load())
		}
		logger.Error("box.identity_unavailable", "message", err.Error())
		return 1
	}
	system := agentSystem{host: host.NewReader(), runner: command.System{}, updates: updates, recentLog: recentLog, downloadDir: os.TempDir(), shutdown: shutdown, led: statuslight.Find(statuslight.LedsRoot, env.LedName)}
	if err := runAgent(ctx, env, logger, system, adapters); err != nil {
		logger.Error("box.failed", "message", err.Error())
		return 1
	}
	logger.Info("box.stopped", "exitCode", exitCode.Load())
	return int(exitCode.Load())
}

// runAgent connects as the thing and serves until ctx ends.
func runAgent(ctx context.Context, env environment.Settings, logger *slog.Logger, system agentSystem, adapters []adapter.Adapter) error {
	tlsConfig, err := broker.LoadTLSConfig(env.CaPath(), env.DeviceCertPath(), env.DeviceKeyPath())
	if err != nil {
		return err
	}

	session := &broker.Session{}
	boxAgent := newAgent(env, logger, session, system, adapters)
	if env.IsBench() {
		if err := boxAgent.applyBenchConfig(ctx); err != nil {
			return err
		}
	}
	defer func() {
		for _, active := range boxAgent.config.Load().Services {
			boxAgent.stopService(active)
		}
	}()
	// docs/contract.md §8: a restart ends any break-glass session, including one a crash left behind.
	boxAgent.breakGlass.CleanStale()
	if err := login.Install(env.Profile.LoginBanner(), login.DefaultPaths, boxAgent.breakGlass.Paths); err != nil {
		logger.Warn("box.login_files_failed", "message", err.Error())
	}
	boxAgent.refreshLED()
	err = session.Start(ctx, broker.Options{
		ServerURL: env.MqttURL,
		TlsConfig: tlsConfig,
		// docs/contract.md §1: the client id must equal the thing name for the IoT policy variables.
		ClientID:         env.ThingName(),
		Logger:           logger,
		OnConnectionUp:   func() { boxAgent.onConnected(ctx) },
		OnConnectionDown: boxAgent.onDisconnected,
		OnMessage: func(topic string, payload []byte) {
			boxAgent.handleMessage(ctx, topic, payload)
		},
	})
	if err != nil {
		return err
	}

	if !env.IsBench() {
		go boxAgent.runShadowWorker(ctx)
	}
	boxAgent.runTelemetry(ctx)
	<-session.Done()
	boxAgent.breakGlass.Wait()
	return nil
}
