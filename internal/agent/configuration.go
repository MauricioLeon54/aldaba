package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/MauricioLeon54/aldaba/internal/shadow"
	"github.com/MauricioLeon54/aldaba/internal/textlimit"
	"github.com/MauricioLeon54/aldaba/internal/version"
)

// applyDesired converges the box to one desired document and returns the error to report, if any.
// Only a fully applied config replaces the running one.
func (boxAgent *agent) applyDesired(ctx context.Context, raw json.RawMessage) error {
	var desired shadow.Desired
	if err := json.Unmarshal(raw, &desired); err != nil {
		return fmt.Errorf("desired config is not valid JSON: %w", err)
	}
	// Already applied, or already attempted and failed: re-running a failed LAN change on every
	// reconnect would flap the site's network. A new configVersion is the way to try again.
	if boxAgent.isKnownConfigVersion(desired.ConfigVersion) {
		return boxAgent.lastApplyError()
	}
	boxAgent.attemptedVersion.Store(desired.ConfigVersion)
	plan, err := boxAgent.planConfig(desired)
	if err != nil {
		return err
	}
	if plan.lan != nil {
		if err := boxAgent.convergeLan(ctx, *plan.lan, plan.config.Services); err != nil {
			return err
		}
	}
	boxAgent.activate(ctx, plan.config)
	boxAgent.logger.Info("box.config_applied", "configVersion", plan.config.ConfigVersion, "siteId", plan.config.SiteID, "adapters", len(plan.config.Services))
	// The config is applied either way; a refused subscription reconnects (see the function).
	boxAgent.subscribeChannelOrReconnect(ctx)
	return nil
}

func (boxAgent *agent) lastApplyError() error {
	if message := boxAgent.applyError.Load(); message != nil {
		return errors.New(*message)
	}
	return nil
}

func (boxAgent *agent) buildShadowReport() shadow.Update {
	var update shadow.Update
	update.State.Reported = shadow.Reported{ApplyError: boxAgent.applyError.Load(), AgentVersion: version.Agent, ImageVersion: boxAgent.imageVersion}
	if version := boxAgent.config.Load().ConfigVersion; version > 0 {
		update.State.Reported.AppliedConfigVersion = &version
	}
	return update
}

func (boxAgent *agent) reportShadow(ctx context.Context) {
	if err := boxAgent.mqtt.PublishJSON(ctx, boxAgent.shadow.Update, boxAgent.buildShadowReport()); err != nil {
		boxAgent.logger.Error("box.shadow_report_failed", "message", err.Error())
	}
}

// requestShadow asks for the full document; a delta only triggers this, so the agent always acts
// on the complete desired state rather than a diff against a reported state it never mirrors.
func (boxAgent *agent) requestShadow(ctx context.Context) {
	if err := boxAgent.mqtt.PublishJSON(ctx, boxAgent.shadow.Get, struct{}{}); err != nil {
		boxAgent.logger.Error("box.shadow_get_failed", "message", err.Error())
	}
}

// enqueueDesired hands a document to the single shadow worker. Only the newest pending document
// matters: an older one queued behind a 60 s LAN guard is dropped.
func (boxAgent *agent) enqueueDesired(raw json.RawMessage) {
	for {
		select {
		case boxAgent.shadowWork <- raw:
			return
		default:
			select {
			case <-boxAgent.shadowWork:
			default:
			}
		}
	}
}

// runShadowWorker applies desired documents one at a time and reports after each.
func (boxAgent *agent) runShadowWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case raw := <-boxAgent.shadowWork:
			hasDesired := len(raw) > 0 && string(raw) != "null"
			if hasDesired {
				err := boxAgent.applyDesired(ctx, raw)
				boxAgent.setApplyError(err)
			}
			boxAgent.reportShadow(ctx)
			// A new device is checked now, so the console and the LED do not wait a full interval.
			// No desired document (a fresh box's 404) changes nothing the on-connect sample missed.
			if hasDesired {
				boxAgent.requestTelemetryNow()
			}
		}
	}
}

func (boxAgent *agent) setApplyError(err error) {
	if err == nil {
		boxAgent.applyError.Store(nil)
		return
	}
	message := err.Error()
	boxAgent.logger.Warn("box.config_apply_failed", "message", message)
	boxAgent.applyError.Store(&message)
}

func (boxAgent *agent) handleShadowMessage(ctx context.Context, topic string, payload []byte) {
	switch topic {
	case boxAgent.shadow.GetAccepted:
		var document shadow.GetAccepted
		if err := json.Unmarshal(payload, &document); err != nil {
			boxAgent.logger.Error("box.shadow_malformed", "message", err.Error())
			return
		}
		boxAgent.enqueueDesired(document.State.Desired)
	case boxAgent.shadow.GetRejected:
		// 404 before the server ever wrote the shadow: nothing to apply, but say who we are.
		boxAgent.logger.Info("box.shadow_get_rejected", "response", textlimit.Truncate(string(payload), 256))
		boxAgent.enqueueDesired(nil)
	case boxAgent.shadow.UpdateDelta:
		// `reported` never mirrors `desired`, so IoT publishes a delta after every shadow update,
		// including this agent's own reports. Acting on those would loop report → delta → get →
		// report forever (bench, 2026-10-01: ~9 shadow updates and 7 telemetry samples a second).
		// Only a configVersion this box has neither applied nor attempted is new work.
		if boxAgent.isKnownConfigVersion(shadow.ReadDeltaConfigVersion(payload)) {
			return
		}
		boxAgent.requestShadow(ctx)
	case boxAgent.shadow.UpdateRejected:
		boxAgent.logger.Error("box.shadow_update_rejected", "response", textlimit.Truncate(string(payload), 256))
	}
}

func (boxAgent *agent) isKnownConfigVersion(configVersion int64) bool {
	return configVersion != 0 && (configVersion == boxAgent.config.Load().ConfigVersion || configVersion == boxAgent.attemptedVersion.Load())
}
