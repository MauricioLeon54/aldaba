package agent

import (
	"testing"

	"github.com/MauricioLeon54/aldaba/internal/site"
	"github.com/MauricioLeon54/aldaba/internal/statuslight"
	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

func TestChooseLedPattern(t *testing.T) {
	config := &site.Config{SiteID: testkit.SiteID}
	check := func(checked *site.Config, reachable ...bool) *site.Check {
		devices := []site.DeviceHealth{}
		for _, isReachable := range reachable {
			devices = append(devices, site.DeviceHealth{Reachable: isReachable, Status: "OUT_OF_PAPER"})
		}
		return &site.Check{Config: checked, Adapters: []site.AdapterHealth{{Devices: devices}}}
	}
	cases := []struct {
		name        string
		isConnected bool
		check       *site.Check
		want        statuslight.Pattern
	}{
		{"no cloud", false, check(config, true), statuslight.FastBlink},
		{"every device answers, whatever it says", true, check(config, true, true), statuslight.Solid},
		{"one device does not answer", true, check(config, true, false), statuslight.SlowBlink},
		{"not checked yet", true, nil, statuslight.SlowBlink},
		{"a check of a previous configuration", true, check(site.Unassigned(), true), statuslight.SlowBlink},
		{"no device", true, check(config), statuslight.SlowBlink},
		{"unassigned", true, &site.Check{Config: config}, statuslight.SlowBlink},
	}
	for _, testCase := range cases {
		if got := chooseLedPattern(testCase.isConnected, config, testCase.check); got != testCase.want {
			t.Errorf("%s: got %d, want %d", testCase.name, got, testCase.want)
		}
	}
}
