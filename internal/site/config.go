// Package site is the configuration in use and the state of the devices it names.
package site

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
)

// ActiveService is one configured adapter of the current site. settings is its canonical JSON: a new
// configuration that leaves it unchanged keeps the same service running, with whatever it has queued.
type ActiveService struct {
	Adapter  adapter.Adapter
	Settings string
	Service  adapter.Service
	// stop ends the service's event source and waits for it. Nil until it is started.
	Stop func()
}

// CanonicalJSON makes two documents that differ only in key order or spaces equal. Numbers keep their
// source text.
func CanonicalJSON(raw json.RawMessage) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(value)
	return string(encoded), err
}

const DefaultTelemetryInterval = 60 * time.Second

// Config is the configuration the box is acting on right now. It is replaced as a whole,
// never field by field, so a request never sees half of one and half of another.
type Config struct {
	ConfigVersion int64
	SiteID        string
	// services are the configured adapters, in name order. Empty while the box is unassigned.
	Services           []ActiveService
	CredentialsVersion int64
	TelemetryInterval  time.Duration
}

func Unassigned() *Config {
	return &Config{TelemetryInterval: DefaultTelemetryInterval}
}

func (config *Config) ServiceNamed(name string) *ActiveService {
	for index := range config.Services {
		if config.Services[index].Adapter.Name == name {
			return &config.Services[index]
		}
	}
	return nil
}
