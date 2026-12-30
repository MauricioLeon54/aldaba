package host

import (
	"testing"
)

func TestHostSnapshotParsesFixtureProcFiles(t *testing.T) {
	reader := Reader{
		Root:          "testdata/glinet",
		storageFreeKb: func() (int64, error) { return 7130000, nil },
		interfaceIPv4: func(names []string) string {
			return map[string]string{"eth0": "192.168.1.20", "br-lan": "192.168.8.1"}[names[0]]
		},
	}

	snapshot := reader.Snapshot()

	if *snapshot.UptimeSec != 1234 || *snapshot.LoadAvg1 != 0.01 || *snapshot.MemTotalKb != 1013972 || *snapshot.MemAvailableKb != 927556 {
		t.Errorf("unexpected snapshot: %+v", snapshot)
	}
	if *snapshot.TemperatureMilliC != 45504 || *snapshot.StorageFreeKb != 7130000 || snapshot.WanIP != "192.168.1.20" || snapshot.LanIP != "192.168.8.1" {
		t.Errorf("unexpected snapshot: %+v", snapshot)
	}
}

func TestHostSnapshotLeavesUnreadableValuesOut(t *testing.T) {
	snapshot := Reader{Root: "testdata/missing"}.Snapshot()
	if snapshot.UptimeSec != nil || snapshot.LoadAvg1 != nil || snapshot.MemTotalKb != nil || snapshot.TemperatureMilliC != nil || snapshot.StorageFreeKb != nil {
		t.Errorf("expected every value absent: %+v", snapshot)
	}
}

func TestProcParsersRejectGarbage(t *testing.T) {
	if _, err := parseUptimeSec(""); err == nil {
		t.Error("empty uptime")
	}
	if _, err := parseLoadAvg1("abc"); err == nil {
		t.Error("non-numeric load")
	}
	if _, err := parseMemInfoKb("MemFree: 1 kB\n", "MemAvailable"); err == nil {
		t.Error("missing key")
	}
	if _, err := parseMemInfoKb("MemAvailableX: 5 kB\nMemAvailable: 7 kB", "MemAvailable"); err != nil {
		t.Error("a longer key with the same prefix must not match first")
	}
}

func TestReadImageVersionPrefersTheImagesOwnStamp(t *testing.T) {
	cases := map[string]string{
		"testdata/image":   "demo-2026.10.1",
		"testdata/glinet":  "stock-glinet-4.7.13",
		"testdata/missing": "unknown",
	}
	for root, want := range cases {
		if got := (Reader{Root: root}).ReadImageVersion(); got != want {
			t.Errorf("%s: got %s, want %s", root, got, want)
		}
	}
}
