package telemetry

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/host"
	"github.com/MauricioLeon54/aldaba/internal/site"
	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

func TestTelemetrySampleMatchesTheContractShape(t *testing.T) {
	config := &site.Config{ConfigVersion: 3, SiteID: testkit.SiteID}
	latencyMs := int64(1)
	check := &site.Check{Config: config, Adapters: []site.AdapterHealth{{Name: "printer", CheckedAt: "2026-09-30T19:28:05.000Z", Devices: []site.DeviceHealth{{ID: "d1", Reachable: true, LatencyMs: &latencyMs}, {ID: "d2", Status: "OUT_OF_PAPER"}}}}}
	var counters Counters
	counters.Delivered.Store(12)
	counters.Rejected.Store(1)
	lastRequestAt := time.Date(2026, 9, 30, 19, 27, 50, 0, time.UTC)
	counters.LastRequestAt.Store(&lastRequestAt)
	snapshot := host.Reader{Root: "../host/testdata/glinet"}.Snapshot()
	snapshot.WanIP, snapshot.LanIP = "192.168.1.20", "192.168.8.1"

	sample := BuildSample(testkit.Thing, "stock-glinet-4.7.13", time.Date(2026, 9, 30, 19, 28, 5, 99e6, time.UTC), snapshot, config, check, &counters)
	encoded, _ := json.Marshal(sample)

	want := `{"schemaVersion":1,"thingName":"demo-dev-box-0200c0ffee01","agentVersion":"dev","imageVersion":"stock-glinet-4.7.13","sentAt":"2026-09-30T19:28:05.099Z","uptimeSec":1234,"loadAvg1":0.01,"memTotalKb":1013972,"memAvailableKb":927556,"temperatureMilliC":45504,"wanIp":"192.168.1.20","lanIp":"192.168.8.1","configVersion":3,"adapters":[{"name":"printer","checkedAt":"2026-09-30T19:28:05.000Z","devices":[{"id":"d1","reachable":true,"latencyMs":1},{"id":"d2","reachable":false,"status":"OUT_OF_PAPER"}]}],"counters":{"delivered":12,"failed":0,"rejected":1},"lastRequestAt":"2026-09-30T19:27:50.000Z"}`
	if string(encoded) != want {
		t.Fatalf("got  %s\nwant %s", encoded, want)
	}
}

func TestTelemetrySampleIgnoresACheckOfAPreviousConfiguration(t *testing.T) {
	stale := &site.Check{Config: site.Unassigned(), Adapters: []site.AdapterHealth{{Name: "printer"}}}
	encoded, _ := json.Marshal(BuildSample("t", "unknown", time.Now(), host.Snapshot{}, site.Unassigned(), stale, &Counters{}))
	if !strings.Contains(string(encoded), `"adapters":[]`) || strings.Contains(string(encoded), "configVersion") {
		t.Fatalf("unassigned sample: %s", encoded)
	}
}
