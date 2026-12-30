package site

import (
	"strings"
	"testing"

	"github.com/MauricioLeon54/aldaba/adapter"
)

func TestDeviceHealthIsBounded(t *testing.T) {
	reported := make([]adapter.DeviceHealth, maxDevicesPerAdapter+5)
	reported[0] = adapter.DeviceHealth{ID: strings.Repeat("x", 100), Status: "text the device wrote"}
	bounded := boundDevices(reported)
	if len(bounded) != maxDevicesPerAdapter || len(bounded[0].ID) != 64 || bounded[0].Status != "INVALID_STATUS" {
		t.Fatalf("unexpected devices: %d %+v", len(bounded), bounded[0])
	}
}
