package agent

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/lan"
	"github.com/MauricioLeon54/aldaba/internal/site"
)

// convergeLan applies a LAN change and keeps it only if at least one of the site's devices answers
// within the guard window; otherwise it restores the previous settings. A wrong address must not
// strand a box nobody can visit. One device is enough: another may simply be switched off.
func (boxAgent *agent) convergeLan(ctx context.Context, wanted lan.Settings, services []site.ActiveService) error {
	previous, err := boxAgent.lan.Current(ctx)
	if err != nil {
		return fmt.Errorf("read current LAN: %w", err)
	}
	if previous.Matches(wanted) {
		return nil
	}

	boxAgent.logger.Info("box.lan_changing", "from", previous.String(), "to", wanted.String())
	applyErr := boxAgent.lan.Apply(ctx, wanted)
	if applyErr == nil && boxAgent.waitForAnyDevice(ctx, services) {
		boxAgent.logger.Info("box.lan_changed", "lan", wanted.String())
		return nil
	}

	if err := boxAgent.lan.Apply(ctx, previous); err != nil {
		boxAgent.logger.Error("box.lan_rollback_failed", "message", err.Error())
		return fmt.Errorf("LAN change to %s failed and the rollback to %s failed too: %w", wanted, previous, err)
	}
	if applyErr != nil {
		return fmt.Errorf("LAN change to %s failed, previous LAN restored: %w", wanted, applyErr)
	}
	boxAgent.logger.Warn("box.lan_rolled_back", "lan", previous.String())
	return fmt.Errorf("LAN change to %s rolled back: no device answered within %d s", wanted, int(boxAgent.lanGuardWindow.Seconds()))
}

func (boxAgent *agent) waitForAnyDevice(ctx context.Context, services []site.ActiveService) bool {
	deadline := time.Now().Add(boxAgent.lanGuardWindow)
	for {
		for _, adapter := range site.CheckServices(ctx, services) {
			if slices.ContainsFunc(adapter.Devices, func(device site.DeviceHealth) bool { return device.Reachable }) {
				return true
			}
		}
		if time.Now().Add(boxAgent.lanGuardInterval).After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(boxAgent.lanGuardInterval):
		}
	}
}
