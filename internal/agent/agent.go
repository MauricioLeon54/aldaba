// Package agent is the running box: it joins the connection, the configuration, the adapters, the
// commands and the health reports. It is the only package that knows all the others.
package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/breakglass"
	"github.com/MauricioLeon54/aldaba/internal/command"
	"github.com/MauricioLeon54/aldaba/internal/credentials"
	"github.com/MauricioLeon54/aldaba/internal/environment"
	"github.com/MauricioLeon54/aldaba/internal/host"
	"github.com/MauricioLeon54/aldaba/internal/job"
	"github.com/MauricioLeon54/aldaba/internal/lan"
	"github.com/MauricioLeon54/aldaba/internal/logring"
	"github.com/MauricioLeon54/aldaba/internal/release"
	"github.com/MauricioLeon54/aldaba/internal/request"
	"github.com/MauricioLeon54/aldaba/internal/shadow"
	"github.com/MauricioLeon54/aldaba/internal/site"
	"github.com/MauricioLeon54/aldaba/internal/statuslight"
	"github.com/MauricioLeon54/aldaba/internal/telemetry"
	"github.com/MauricioLeon54/aldaba/internal/version"
)

// agent holds the state shared by the channel, the shadow, telemetry and jobs.
type agent struct {
	env          environment.Settings
	logger       *slog.Logger
	mqtt         channelSubscriber
	host         host.Reader
	imageVersion string
	adapters     []adapter.Adapter
	config       atomic.Pointer[site.Config]
	counters     telemetry.Counters
	recent       request.Recent
	lastCheck    atomic.Pointer[site.Check]
	telemetryNow chan struct{}

	shadow           shadow.Topics
	shadowWork       chan json.RawMessage
	lan              lan.Controller
	lanGuardWindow   time.Duration
	lanGuardInterval time.Duration
	applyError       atomic.Pointer[string]
	attemptedVersion atomic.Int64

	jobs      job.Topics
	installer *release.Installer
	jobRunner job.History
	runner    command.Runner
	updates   *release.Guard
	recentLog *logring.Ring
	shutdown  func(exitCode int)

	led         statuslight.Light
	isConnected atomic.Bool

	subscriptionMu   sync.Mutex
	subscribedTopics map[string]bool

	channelRetryDelay   time.Duration
	isChannelRetryArmed atomic.Bool

	credentials *credentials.Store
	breakGlass  *breakglass.Manager
}

// agentSystem is everything the agent needs from the OS and the process, swapped for fakes in
// tests. shutdown ends the process so procd restarts it.
type agentSystem struct {
	host        host.Reader
	runner      command.Runner
	updates     *release.Guard
	recentLog   *logring.Ring
	downloadDir string
	shutdown    func(exitCode int)
	led         statuslight.Light
}

func newAgent(env environment.Settings, logger *slog.Logger, mqtt channelSubscriber, system agentSystem, adapters []adapter.Adapter) *agent {
	boxAgent := &agent{
		env:              env,
		logger:           logger,
		mqtt:             mqtt,
		host:             system.host,
		imageVersion:     system.host.ReadImageVersion(),
		adapters:         adapters,
		telemetryNow:     make(chan struct{}, 1),
		shadow:           shadow.BuildTopics(env.ThingName()),
		shadowWork:       make(chan json.RawMessage, 1),
		lan:              lan.Uci{Runner: system.runner},
		lanGuardWindow:   lanGuardWindow,
		lanGuardInterval: lanGuardProbeInterval,
		jobs:             job.BuildTopics(env.ThingName()),
		runner:           system.runner,
		updates:          system.updates,
		recentLog:        system.recentLog,
		shutdown:         system.shutdown,
		led:              system.led,

		subscribedTopics:  map[string]bool{},
		channelRetryDelay: channelRetryDelay,
	}
	boxAgent.installer = &release.Installer{
		ServiceName: env.Profile.ServiceName(),
		KeyPath:     env.ReleaseKeyPath(),
		DownloadDir: system.downloadDir,
		Guard:       system.updates,
		Client:      release.NewHTTPClient(),
		Runner:      system.runner,
		Logger:      logger,
	}
	boxAgent.breakGlass = breakglass.New(env.Profile, env.Serial, version.Agent, logger, boxAgent.reportJob)
	boxAgent.credentials = &credentials.Store{
		RetryDelay: credentials.AnswerTimeout,
		Logger:     logger,
		Publish: func(ctx context.Context, requestID string) error {
			return mqtt.PublishJSON(ctx, env.BoxTopic("credentials/get"), map[string]string{"requestId": requestID})
		},
		Changed: boxAgent.requestTelemetryNow,
	}
	if boxAgent.led == nil {
		boxAgent.led = statuslight.NoLED{}
	}
	boxAgent.config.Store(site.Unassigned())
	return boxAgent
}
