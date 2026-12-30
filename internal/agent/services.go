package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/request"
	"github.com/MauricioLeon54/aldaba/internal/site"
	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

const eventSourceRestart = 30 * time.Second

const serviceStopTimeout = 10 * time.Second

func (boxAgent *agent) accessFor(siteID string, adapterName string) adapter.Access {
	return adapter.Access{
		Credentials: func() *adapter.Credentials { return boxAgent.credentials.ForAdapter(adapterName) },
		Logger:      boxAgent.logger.With("adapter", adapterName),
		DataDir:     filepath.Join(boxAgent.env.DataDir(), siteID, adapterName),
	}
}

// activate makes config the running one. A service whose settings did not change keeps running; the
// ones that go stop before the new ones start, so two never drive the same device.
func (boxAgent *agent) activate(ctx context.Context, config *site.Config) {
	previous := boxAgent.config.Load()
	for _, old := range previous.Services {
		// planServices copies a kept service with its stop; a new one has none yet.
		if kept := config.ServiceNamed(old.Adapter.Name); kept == nil || kept.Stop == nil {
			boxAgent.stopService(old)
		}
	}
	if err := removeOtherSitesData(boxAgent.env.DataDir(), config.SiteID); err != nil {
		boxAgent.logger.Error("box.site_data_cleanup_failed", "message", err.Error())
	}
	for index := range config.Services {
		active := &config.Services[index]
		if active.Stop == nil {
			active.Stop = boxAgent.startService(ctx, config.SiteID, *active)
		}
	}
	boxAgent.config.Store(config)
	boxAgent.credentials.Follow(ctx, previous.SiteID != config.SiteID, config.CredentialsVersion)
}

// removeOtherSitesData deletes what adapters stored for any site but SiteID: a box moved to another
// customer must not carry the previous one's data.
func removeOtherSitesData(dataDir string, siteID string) error {
	entries, err := os.ReadDir(dataDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		if entry.Name() != siteID {
			errs = append(errs, os.RemoveAll(filepath.Join(dataDir, entry.Name())))
		}
	}
	return errors.Join(errs...)
}

func (boxAgent *agent) stopService(active site.ActiveService) {
	if active.Stop != nil {
		active.Stop()
	}
}

// startService runs the service's event source, if it is one, and returns how to stop it.
func (boxAgent *agent) startService(ctx context.Context, siteID string, active site.ActiveService) func() {
	source, isSource := active.Service.(adapter.EventSource)
	if !isSource {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	logger := boxAgent.logger.With("adapter", active.Adapter.Name)
	topic := boxAgent.env.Profile.AdapterTopic(boxAgent.env.Stage, siteID, active.Adapter.Name, "event")
	go func() {
		defer close(done)
		for {
			err := source.Run(ctx, boxAgent.emitTo(topic))
			if ctx.Err() != nil {
				return
			}
			message := "ended early"
			if err != nil {
				message = textlimit.Truncate(err.Error(), request.MaxErrorMessageBytes)
			}
			logger.Error("box.event_source_stopped", "message", message, "restartInSec", int(eventSourceRestart.Seconds()))
			select {
			case <-ctx.Done():
				return
			case <-time.After(eventSourceRestart):
			}
		}
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(serviceStopTimeout):
			logger.Error("box.event_source_stuck", "message", "did not stop in time")
		}
	}
}
