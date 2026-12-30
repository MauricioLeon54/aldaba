// Package telemetry builds the health report.
package telemetry

import (
	"time"

	"github.com/MauricioLeon54/aldaba/internal/host"
	"github.com/MauricioLeon54/aldaba/internal/site"
	"github.com/MauricioLeon54/aldaba/internal/timestamp"
	"github.com/MauricioLeon54/aldaba/internal/version"
)

const schemaVersion = 1

// sample is docs/contract.md §4. Field order is the contract's; every field but the first four and
// the counters is omitted when unknown. Nothing a device answered and nothing secret, ever.
type sample struct {
	SchemaVersion     int                  `json:"schemaVersion"`
	ThingName         string               `json:"thingName"`
	AgentVersion      string               `json:"agentVersion"`
	ImageVersion      string               `json:"imageVersion,omitempty"`
	SentAt            string               `json:"sentAt"`
	UptimeSec         *int64               `json:"uptimeSec,omitempty"`
	LoadAvg1          *float64             `json:"loadAvg1,omitempty"`
	MemTotalKb        *int64               `json:"memTotalKb,omitempty"`
	MemAvailableKb    *int64               `json:"memAvailableKb,omitempty"`
	StorageFreeKb     *int64               `json:"storageFreeKb,omitempty"`
	TemperatureMilliC *int64               `json:"temperatureMilliC,omitempty"`
	WanIP             string               `json:"wanIp,omitempty"`
	LanIP             string               `json:"lanIp,omitempty"`
	ConfigVersion     *int64               `json:"configVersion,omitempty"`
	Adapters          []site.AdapterHealth `json:"adapters"`
	Counters          sampleCounters       `json:"counters"`
	LastRequestAt     string               `json:"lastRequestAt,omitempty"`
}

type sampleCounters struct {
	Delivered int64 `json:"delivered"`
	Failed    int64 `json:"failed"`
	Rejected  int64 `json:"rejected"`
}

// BuildSample assembles one sample from already-gathered values. Pure, so its shape is
// testable without a device.
func BuildSample(thingName string, imageVersion string, sentAt time.Time, host host.Snapshot, config *site.Config, check *site.Check, counters *Counters) sample {
	sample := sample{
		SchemaVersion:     schemaVersion,
		ThingName:         thingName,
		AgentVersion:      version.Agent,
		ImageVersion:      imageVersion,
		SentAt:            timestamp.Format(sentAt),
		UptimeSec:         host.UptimeSec,
		LoadAvg1:          host.LoadAvg1,
		MemTotalKb:        host.MemTotalKb,
		MemAvailableKb:    host.MemAvailableKb,
		StorageFreeKb:     host.StorageFreeKb,
		TemperatureMilliC: host.TemperatureMilliC,
		WanIP:             host.WanIP,
		LanIP:             host.LanIP,
		Adapters:          []site.AdapterHealth{},
		Counters: sampleCounters{
			Delivered: counters.Delivered.Load(),
			Failed:    counters.Failed.Load(),
			Rejected:  counters.Rejected.Load(),
		},
	}
	if config.ConfigVersion > 0 {
		configVersion := config.ConfigVersion
		sample.ConfigVersion = &configVersion
	}
	if check != nil && check.Config == config && len(check.Adapters) > 0 {
		sample.Adapters = check.Adapters
	}
	if lastRequestAt := counters.LastRequestAt.Load(); lastRequestAt != nil {
		sample.LastRequestAt = timestamp.Format(*lastRequestAt)
	}
	return sample
}
