package environment

import (
	"errors"
	"testing"

	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

func validEnv() map[string]string {
	return map[string]string{
		"ALDABA_STAGE":    "dev",
		"ALDABA_MQTT_URL": "mqtts://example-ats.iot.us-east-1.amazonaws.com:8883",
	}
}

func getenvFrom(env map[string]string) func(string) string {
	return func(name string) string { return env[name] }
}

func wanMAC(mac string) func() (string, error) {
	return func() (string, error) { return mac, nil }
}

func TestLoadAgentEnvDerivesIdentityAndDefaults(t *testing.T) {
	env, err := Load(testkit.Profile, getenvFrom(validEnv()), wanMAC("02:00:C0:FF:EE:01\n"))
	if err != nil {
		t.Fatal(err)
	}
	if env.ThingName() != testkit.Thing || env.IsBench() || env.ConfigDir != "/etc/demo-box" || env.DeviceCertPath() != "/etc/demo-box/device.pem.crt" {
		t.Errorf("unexpected env: %+v", env)
	}
}

func TestLoadAgentEnvHonoursOverrides(t *testing.T) {
	values := validEnv()
	values["ALDABA_STAGE"] = "prod"
	values["ALDABA_SERIAL"] = "AABBCCDDEEFF"
	values["ALDABA_CONFIG_DIR"] = "/tmp/box"
	values["ALDABA_BENCH_CONFIG"] = "/tmp/desired.json"
	env, err := Load(testkit.Profile, getenvFrom(values), func() (string, error) { return "", errors.New("must not be read") })
	if err != nil {
		t.Fatal(err)
	}
	if env.ThingName() != "demo-prod-box-aabbccddeeff" || env.ReleaseKeyPath() != "/tmp/box/release.pub.pem" || !env.IsBench() {
		t.Errorf("unexpected env: %+v", env)
	}
}

func TestLoadAgentEnvRejectsMissingOrMalformedValues(t *testing.T) {
	cases := map[string]struct{ name, value string }{
		"no stage":              {"ALDABA_STAGE", ""},
		"a stage of no product": {"ALDABA_STAGE", "staging"},
		"no broker":             {"ALDABA_MQTT_URL", ""},
		"a broker without TLS":  {"ALDABA_MQTT_URL", "mqtt://host:1883"},
		"a serial that is none": {"ALDABA_SERIAL", "box-1"},
	}
	for name, testCase := range cases {
		values := validEnv()
		values[testCase.name] = testCase.value
		if _, err := Load(testkit.Profile, getenvFrom(values), wanMAC("02:00:c0:ff:ee:01")); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := Load(testkit.Profile, getenvFrom(validEnv()), func() (string, error) { return "", errors.New("no such device") }); err == nil {
		t.Error("a box without a serial must not start")
	}
}
