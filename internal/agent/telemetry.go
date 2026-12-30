package agent

import (
	"context"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/site"
	"github.com/MauricioLeon54/aldaba/internal/telemetry"
)

// checkSite checks the current site's devices and records the result.
func (boxAgent *agent) checkSite(ctx context.Context) *site.Check {
	config := boxAgent.config.Load()
	check := &site.Check{Config: config, Adapters: site.CheckServices(ctx, config.Services)}
	boxAgent.lastCheck.Store(check)
	boxAgent.refreshLED()
	return check
}

func (boxAgent *agent) publishTelemetry(ctx context.Context) {
	check := boxAgent.checkSite(ctx)
	sample := telemetry.BuildSample(boxAgent.env.ThingName(), boxAgent.imageVersion, time.Now(), boxAgent.host.Snapshot(), check.Config, check, &boxAgent.counters)
	if err := boxAgent.mqtt.PublishJSON(ctx, boxAgent.env.BoxTopic("telemetry"), sample); err != nil {
		boxAgent.logger.Warn("box.telemetry_publish_failed", "message", err.Error())
	}
}

// runTelemetry publishes every telemetryIntervalSec, re-read after each sample so a shadow change
// takes effect on the next tick, and immediately whenever telemetryNow is signalled (on connect).
func (boxAgent *agent) runTelemetry(ctx context.Context) {
	timer := time.NewTimer(boxAgent.config.Load().TelemetryInterval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-boxAgent.telemetryNow:
			timer.Stop()
		}
		boxAgent.publishTelemetry(ctx)
		timer.Reset(boxAgent.config.Load().TelemetryInterval)
	}
}

func (boxAgent *agent) requestTelemetryNow() {
	select {
	case boxAgent.telemetryNow <- struct{}{}:
	default:
	}
}
