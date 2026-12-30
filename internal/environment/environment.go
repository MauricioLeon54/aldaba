// Package environment is everything the program reads from its surroundings at start-up.
package environment

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/MauricioLeon54/aldaba/profile"
)

// Settings is the product's profile plus everything the process reads from its environment and disk
// at start-up, once. Load is the only place that reads the environment.
type Settings struct {
	Profile   profile.Profile
	Stage     string
	MqttURL   *url.URL
	ConfigDir string
	Serial    string
	LedName   string
	// benchConfigPath is set only on a desk kit against a plain broker without shadows or jobs: a file
	// with the desired configuration. A field box never sets it: its configuration comes only from the
	// server, never from a file someone on site could edit.
	BenchConfigPath string
}

func (env Settings) IsBench() bool { return env.BenchConfigPath != "" }

func (env Settings) CaPath() string { return filepath.Join(env.ConfigDir, "AmazonRootCA1.pem") }

func (env Settings) ClaimCertPath() string { return filepath.Join(env.ConfigDir, "claim.pem.crt") }

func (env Settings) ClaimKeyPath() string { return filepath.Join(env.ConfigDir, "claim.pem.key") }

func (env Settings) DeviceCertPath() string { return filepath.Join(env.ConfigDir, "device.pem.crt") }

func (env Settings) DeviceKeyPath() string { return filepath.Join(env.ConfigDir, "device.pem.key") }

func (env Settings) ReleaseKeyPath() string { return filepath.Join(env.ConfigDir, "release.pub.pem") }

func (env Settings) DataDir() string { return filepath.Join(env.ConfigDir, "data") }

func (env Settings) UpdateStatePath() string {
	return filepath.Join(env.ConfigDir, "update-state.json")
}

func (env Settings) ThingName() string { return env.Profile.ThingName(env.Stage, env.Serial) }

func (env Settings) BoxTopic(name string) string {
	return env.Profile.BoxTopic(env.Stage, env.ThingName(), name)
}

// Load fails on the first missing or malformed value: a box must never start half-configured.
// readWanMAC is injected so tests do not need /sys.
func Load(profile profile.Profile, getenv func(string) string, readWanMAC func() (string, error)) (Settings, error) {
	env := Settings{Profile: profile, LedName: getenv("ALDABA_LED"), BenchConfigPath: getenv("ALDABA_BENCH_CONFIG")}

	env.Stage = getenv("ALDABA_STAGE")
	if !profile.HasStage(env.Stage) {
		return env, fmt.Errorf("ALDABA_STAGE must be one of %s", strings.Join(profile.Stages, ", "))
	}

	mqttURL, err := url.Parse(getenv("ALDABA_MQTT_URL"))
	if err != nil || mqttURL.Scheme != "mqtts" || mqttURL.Host == "" {
		return env, errors.New("ALDABA_MQTT_URL must be a URL like mqtts://host:8883")
	}
	env.MqttURL = mqttURL

	env.ConfigDir = "/etc/" + profile.ServiceName()
	if dir := getenv("ALDABA_CONFIG_DIR"); dir != "" {
		env.ConfigDir = dir
	}

	env.Serial, err = resolveSerial(getenv("ALDABA_SERIAL"), readWanMAC)
	return env, err
}
