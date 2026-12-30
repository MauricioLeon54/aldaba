package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/environment"
	"github.com/MauricioLeon54/aldaba/internal/lan"
	"github.com/MauricioLeon54/aldaba/internal/shadow"
	"github.com/MauricioLeon54/aldaba/internal/site"
	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

const (
	minTelemetryIntervalSec = 10
	maxTelemetryIntervalSec = 3600
	lanGuardWindow          = 60 * time.Second
	lanGuardProbeInterval   = 5 * time.Second
)

// configPlan is a validated desired config: what to act on, and the LAN to converge to (nil to
// leave the LAN as it is).
type configPlan struct {
	config *site.Config
	lan    *lan.Settings
}

// planConfig validates the whole document before anything is applied: a config is applied entirely
// or not at all.
func (boxAgent *agent) planConfig(desired shadow.Desired) (configPlan, error) {
	if desired.SchemaVersion != shadow.SchemaVersion {
		return configPlan{}, fmt.Errorf("unsupported schemaVersion %d", desired.SchemaVersion)
	}
	if desired.ConfigVersion < 1 {
		return configPlan{}, errors.New("configVersion must be a positive integer")
	}
	config := &site.Config{ConfigVersion: desired.ConfigVersion, TelemetryInterval: site.DefaultTelemetryInterval}

	if desired.SiteID != nil {
		if !environment.UuidPattern.MatchString(*desired.SiteID) {
			return configPlan{}, errors.New("siteId must be a UUID")
		}
		config.SiteID = *desired.SiteID
	}
	if desired.TelemetryIntervalSec != nil {
		intervalSec := *desired.TelemetryIntervalSec
		if intervalSec < minTelemetryIntervalSec || intervalSec > maxTelemetryIntervalSec {
			return configPlan{}, fmt.Errorf("telemetryIntervalSec must be between %d and %d", minTelemetryIntervalSec, maxTelemetryIntervalSec)
		}
		config.TelemetryInterval = time.Duration(intervalSec) * time.Second
	}
	if desired.CredentialsVersion != nil {
		if *desired.CredentialsVersion < 1 || config.SiteID == "" {
			return configPlan{}, errors.New("credentialsVersion must be a positive integer, on a box with a siteId")
		}
		config.CredentialsVersion = *desired.CredentialsVersion
	}
	var err error
	if config.Services, err = boxAgent.planServices(config.SiteID, desired.Adapters); err != nil {
		return configPlan{}, err
	}
	plan := configPlan{config: config}
	if desired.Lan != nil && desired.Lan.Mode != nil {
		lan, err := shadow.PlanLan(*desired.Lan)
		if err != nil {
			return configPlan{}, err
		}
		// The LAN guard proves a change by reaching a device; without one it could prove nothing.
		if len(config.Services) == 0 {
			return configPlan{}, errors.New("lan cannot change without an adapter to verify it")
		}
		plan.lan = &lan
	}
	return plan, nil
}

// planServices configures every adapter the document names, reusing the running service when neither
// the site nor its settings changed. An adapter this build does not have refuses the whole document,
// so the server learns that the box needs an update instead of silently missing a device.
func (boxAgent *agent) planServices(siteID string, settingsByName map[string]json.RawMessage) ([]site.ActiveService, error) {
	running := boxAgent.config.Load()
	var services []site.ActiveService
	names := slices.Sorted(maps.Keys(settingsByName))
	for _, name := range names {
		raw := settingsByName[name]
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		if siteID == "" {
			return nil, errors.New("adapters need a siteId")
		}
		index := slices.IndexFunc(boxAgent.adapters, func(adapter adapter.Adapter) bool { return adapter.Name == name })
		if index < 0 {
			return nil, fmt.Errorf("adapter %q is not in this version of the box", textlimit.Truncate(name, 64))
		}
		adapter := boxAgent.adapters[index]
		settings, err := site.CanonicalJSON(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: settings are not valid JSON", name)
		}
		if current := running.ServiceNamed(name); current != nil && running.SiteID == siteID && current.Settings == settings {
			services = append(services, *current)
			continue
		}
		service, err := adapter.Configure(raw, boxAgent.accessFor(siteID, name))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		services = append(services, site.ActiveService{Adapter: adapter, Settings: settings, Service: service})
	}
	return services, nil
}
