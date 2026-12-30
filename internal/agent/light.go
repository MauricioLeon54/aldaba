package agent

import (
	"slices"

	"github.com/MauricioLeon54/aldaba/internal/site"
	"github.com/MauricioLeon54/aldaba/internal/statuslight"
)

// chooseLedPattern reads reachability only: solid when every configured device answered. What a device
// answered (no paper, wrong password) is for the console, not for the technician checking the cables.
func chooseLedPattern(isConnected bool, config *site.Config, check *site.Check) statuslight.Pattern {
	if !isConnected {
		return statuslight.FastBlink
	}
	if check == nil || check.Config != config || len(check.Adapters) == 0 {
		return statuslight.SlowBlink
	}
	for _, adapter := range check.Adapters {
		if len(adapter.Devices) == 0 || slices.ContainsFunc(adapter.Devices, func(device site.DeviceHealth) bool { return !device.Reachable }) {
			return statuslight.SlowBlink
		}
	}
	return statuslight.Solid
}

func (boxAgent *agent) refreshLED() {
	boxAgent.led.Show(chooseLedPattern(boxAgent.isConnected.Load(), boxAgent.config.Load(), boxAgent.lastCheck.Load()))
}
