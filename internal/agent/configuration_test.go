package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/lan"
	"github.com/MauricioLeon54/aldaba/internal/shadow"
	"github.com/MauricioLeon54/aldaba/internal/site"
	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

type fakeLan struct {
	mu        sync.Mutex
	state     lan.Settings
	applied   []lan.Settings
	failApply map[string]bool
}

func (lan *fakeLan) Current(context.Context) (lan.Settings, error) {
	lan.mu.Lock()
	defer lan.mu.Unlock()
	return lan.state, nil
}

func (lan *fakeLan) Apply(_ context.Context, settings lan.Settings) error {
	lan.mu.Lock()
	defer lan.mu.Unlock()
	lan.applied = append(lan.applied, settings)
	if lan.failApply[settings.String()] {
		return errors.New("uci failed")
	}
	lan.state = settings
	return nil
}

func shadowAgent(mqtt *fakeMQTT, lan *fakeLan, isDeviceReachable bool) *agent {
	device := &fakeDevice{}
	device.isDown.Store(!isDeviceReachable)
	boxAgent := newAgent(testEnv(), silentLogger, mqtt, agentSystem{}, []adapter.Adapter{device.adapter("printer")})
	boxAgent.lan = lan
	boxAgent.lanGuardWindow = 30 * time.Millisecond
	boxAgent.lanGuardInterval = 5 * time.Millisecond
	return boxAgent
}

const fullDesired = `{"schemaVersion":1,"configVersion":3,"siteId":"11111111-2222-3333-4444-555555555555","telemetryIntervalSec":30,"credentialsVersion":2,"adapters":{"printer":{"host":"192.168.1.100"}},"lan":{"mode":"static","ip":"192.168.1.50","netmask":"255.255.255.0"}}`

func planJSON(raw string) (configPlan, error) {
	var desired shadow.Desired
	if err := json.Unmarshal([]byte(raw), &desired); err != nil {
		return configPlan{}, err
	}
	return shadowAgent(&fakeMQTT{}, &fakeLan{}, true).planConfig(desired)
}

func TestPlanConfigAcceptsTheContractExample(t *testing.T) {
	plan, err := planJSON(fullDesired)
	if err != nil {
		t.Fatal(err)
	}
	if plan.config.ConfigVersion != 3 || plan.config.SiteID != testkit.SiteID || len(plan.config.Services) != 1 || plan.config.CredentialsVersion != 2 || plan.config.TelemetryInterval != 30*time.Second {
		t.Errorf("unexpected config: %+v", plan.config)
	}
	if plan.lan == nil || *plan.lan != (lan.Settings{Proto: "static", Ipaddr: "192.168.1.50", Netmask: "255.255.255.0"}) {
		t.Errorf("unexpected lan: %+v", plan.lan)
	}
}

func TestPlanConfigTreatsNullAndAbsentAsUnassigned(t *testing.T) {
	for _, raw := range []string{
		`{"schemaVersion":1,"configVersion":4,"siteId":null,"adapters":null,"lan":null}`,
		`{"schemaVersion":1,"configVersion":4}`,
		`{"schemaVersion":1,"configVersion":4,"adapters":{"printer":null},"lan":{"mode":null}}`,
	} {
		plan, err := planJSON(raw)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if len(plan.config.Services) != 0 || plan.lan != nil || plan.config.TelemetryInterval != time.Minute {
			t.Errorf("%s: unexpected plan %+v", raw, plan)
		}
	}
}

func TestPlanConfigRejectsInvalidDocuments(t *testing.T) {
	assigned := func(rest string) string {
		return `{"schemaVersion":1,"configVersion":1,"siteId":"` + testkit.SiteID + `",` + rest + `}`
	}
	cases := map[string]string{
		`{"schemaVersion":2,"configVersion":1}`:                                                                         "schemaVersion",
		`{"schemaVersion":1,"configVersion":0}`:                                                                         "configVersion",
		`{"schemaVersion":1,"configVersion":1,"siteId":"site-1"}`:                                                       "siteId",
		`{"schemaVersion":1,"configVersion":1,"telemetryIntervalSec":5}`:                                                "telemetryIntervalSec",
		`{"schemaVersion":1,"configVersion":1,"credentialsVersion":1}`:                                                  "credentialsVersion",
		`{"schemaVersion":1,"configVersion":1,"adapters":{"printer":{"host":"h"}}}`:                                     "adapters need a siteId",
		assigned(`"credentialsVersion":0`):                                                                              "credentialsVersion",
		assigned(`"adapters":{"gate":{"host":"h"}}`):                                                                    `"gate" is not in this version`,
		assigned(`"adapters":{"printer":{}}`):                                                                           "printer: host is required",
		assigned(`"adapters":{"printer":{"host":"h"}},"lan":{"mode":"bridge"}`):                                         "lan.mode",
		assigned(`"adapters":{"printer":{"host":"h"}},"lan":{"mode":"static","ip":"x"}`):                                "lan.ip",
		assigned(`"adapters":{"printer":{"host":"h"}},"lan":{"mode":"static","ip":"10.0.0.2","netmask":"255.0.255.0"}`): "lan.netmask",
		assigned(`"lan":{"mode":"dhcp"}`):                                                                               "without an adapter",
	}
	for raw, wantInErr := range cases {
		if _, err := planJSON(raw); err == nil || !strings.Contains(err.Error(), wantInErr) {
			t.Errorf("%s: expected an error mentioning %q, got %v", raw, wantInErr, err)
		}
	}
}

func TestApplyDesiredKeepsALanChangeWhenADeviceAnswers(t *testing.T) {
	mqtt := &fakeMQTT{}
	lan := &fakeLan{state: lan.Settings{Proto: "dhcp"}}
	boxAgent := shadowAgent(mqtt, lan, true)

	if err := boxAgent.applyDesired(context.Background(), json.RawMessage(fullDesired)); err != nil {
		t.Fatal(err)
	}

	if len(lan.applied) != 1 || lan.state.Ipaddr != "192.168.1.50" {
		t.Errorf("unexpected LAN applies: %+v", lan.applied)
	}
	if config := boxAgent.config.Load(); config.ConfigVersion != 3 || len(config.Services) != 1 {
		t.Errorf("config not applied: %+v", config)
	}
	if len(mqtt.subscribed) != 1 || mqtt.subscribed[0] != requestTopicOf(testkit.SiteID, "printer") {
		t.Errorf("channel not subscribed: %v", mqtt.subscribed)
	}
}

func TestApplyDesiredRollsBackALanChangeWhenNoDeviceAnswers(t *testing.T) {
	mqtt := &fakeMQTT{}
	previous := lan.Settings{Proto: "static", Ipaddr: "192.168.8.1", Netmask: "255.255.255.0"}
	lan := &fakeLan{state: previous}
	boxAgent := shadowAgent(mqtt, lan, false)

	err := boxAgent.applyDesired(context.Background(), json.RawMessage(fullDesired))

	if err == nil || !strings.Contains(err.Error(), "rolled back") || !strings.Contains(err.Error(), "no device answered") {
		t.Fatalf("expected a rollback error, got %v", err)
	}
	if len(lan.applied) != 2 || lan.state != previous {
		t.Errorf("expected apply then restore, got %+v", lan.applied)
	}
	if boxAgent.config.Load().ConfigVersion != 0 || len(mqtt.subscribed) != 0 {
		t.Errorf("nothing of a rolled-back config may be applied")
	}
}

func TestApplyDesiredRestoresTheLanWhenApplyingItFails(t *testing.T) {
	previous := lan.Settings{Proto: "dhcp"}
	lan := &fakeLan{state: previous, failApply: map[string]bool{"static 192.168.1.50/255.255.255.0": true}}
	boxAgent := shadowAgent(&fakeMQTT{}, lan, true)

	err := boxAgent.applyDesired(context.Background(), json.RawMessage(fullDesired))

	if err == nil || !strings.Contains(err.Error(), "previous LAN restored") || lan.state != previous {
		t.Fatalf("unexpected result: %v, lan %+v", err, lan.state)
	}
}

func TestApplyDesiredLeavesAMatchingLanAlone(t *testing.T) {
	lan := &fakeLan{state: lan.Settings{Proto: "static", Ipaddr: "192.168.1.50", Netmask: "255.255.255.0"}}
	boxAgent := shadowAgent(&fakeMQTT{}, lan, false)

	if err := boxAgent.applyDesired(context.Background(), json.RawMessage(fullDesired)); err != nil {
		t.Fatal(err)
	}
	if len(lan.applied) != 0 {
		t.Errorf("an unchanged LAN must not be touched: %+v", lan.applied)
	}
}

func TestApplyDesiredDoesNotRetryAFailedVersion(t *testing.T) {
	lan := &fakeLan{state: lan.Settings{Proto: "dhcp"}}
	boxAgent := shadowAgent(&fakeMQTT{}, lan, false)

	boxAgent.setApplyError(boxAgent.applyDesired(context.Background(), json.RawMessage(fullDesired)))
	err := boxAgent.applyDesired(context.Background(), json.RawMessage(fullDesired))

	if err == nil || len(lan.applied) != 2 {
		t.Fatalf("the same failed version must be reported, not re-applied: %v, %d applies", err, len(lan.applied))
	}
}

func TestApplyDesiredUnassignsAndUnsubscribes(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent := shadowAgent(mqtt, &fakeLan{state: lan.Settings{Proto: "static", Ipaddr: "192.168.1.50", Netmask: "255.255.255.0"}}, true)
	_ = boxAgent.applyDesired(context.Background(), json.RawMessage(fullDesired))

	if err := boxAgent.applyDesired(context.Background(), json.RawMessage(`{"schemaVersion":1,"configVersion":4}`)); err != nil {
		t.Fatal(err)
	}

	if len(boxAgent.config.Load().Services) != 0 || len(mqtt.unsubscribed) != 1 {
		t.Fatalf("expected unassigned and unsubscribed, got %+v %v", boxAgent.config.Load(), mqtt.unsubscribed)
	}
}

func TestShadowReportMatchesTheContract(t *testing.T) {
	boxAgent := shadowAgent(&fakeMQTT{}, &fakeLan{}, true)
	boxAgent.imageVersion = "stock-glinet-4.7.13"

	encoded, _ := json.Marshal(boxAgent.buildShadowReport())
	if want := `{"state":{"reported":{"appliedConfigVersion":null,"applyError":null,"agentVersion":"dev","imageVersion":"stock-glinet-4.7.13"}}}`; string(encoded) != want {
		t.Errorf("got %s", encoded)
	}

	boxAgent.config.Store(&site.Config{ConfigVersion: 3})
	boxAgent.setApplyError(errors.New("boom"))
	encoded, _ = json.Marshal(boxAgent.buildShadowReport())
	if want := `{"state":{"reported":{"appliedConfigVersion":3,"applyError":"boom","agentVersion":"dev","imageVersion":"stock-glinet-4.7.13"}}}`; string(encoded) != want {
		t.Errorf("got %s", encoded)
	}
}

func TestShadowGetAcceptedIsAppliedAndReported(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent := shadowAgent(mqtt, &fakeLan{state: lan.Settings{Proto: "static", Ipaddr: "192.168.1.50", Netmask: "255.255.255.0"}}, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go boxAgent.runShadowWorker(ctx)

	boxAgent.handleMessage(ctx, boxAgent.shadow.GetAccepted, []byte(`{"state":{"desired":`+fullDesired+`},"version":7}`))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, published := range mqtt.publishes() {
			if published.topic == "$aws/things/demo-dev-box-0200c0ffee01/shadow/name/config/update" && strings.Contains(published.payload, `"appliedConfigVersion":3`) {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no report published: %+v", mqtt.publishes())
}

func TestShadowGetRejectedReportsWithoutAnExtraTelemetrySample(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent := shadowAgent(mqtt, &fakeLan{}, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go boxAgent.runShadowWorker(ctx)

	boxAgent.handleMessage(ctx, boxAgent.shadow.GetRejected, []byte(`{"code":404,"message":"No shadow exists with name: 'config'"}`))

	deadline := time.Now().Add(2 * time.Second)
	for len(mqtt.publishes()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(mqtt.publishes()) == 0 {
		t.Fatal("no shadow report published")
	}
	select {
	case <-boxAgent.telemetryNow:
		t.Fatal("a 404 shadow asked for a telemetry sample the on-connect one already covers")
	default:
	}
}

func TestShadowDeltaTriggersAFullGet(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent := shadowAgent(mqtt, &fakeLan{}, true)

	boxAgent.handleMessage(context.Background(), boxAgent.shadow.UpdateDelta, []byte(`{"state":{"configVersion":4}}`))

	if published := mqtt.publishes(); len(published) != 1 || published[0].topic != "$aws/things/demo-dev-box-0200c0ffee01/shadow/name/config/get" {
		t.Fatalf("unexpected publishes: %+v", published)
	}
}

func TestShadowDeltaForAnAppliedConfigVersionIsIgnored(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent := shadowAgent(mqtt, &fakeLan{}, true)
	boxAgent.config.Store(&site.Config{ConfigVersion: 4, TelemetryInterval: site.DefaultTelemetryInterval})

	// What IoT publishes after the agent's own report, while `reported` does not mirror `desired`.
	boxAgent.handleMessage(context.Background(), boxAgent.shadow.UpdateDelta, []byte(`{"state":{"configVersion":4,"telemetryIntervalSec":60},"version":18444}`))

	if published := mqtt.publishes(); len(published) != 0 {
		t.Fatalf("a delta for the applied version must not start another get/report cycle: %+v", published)
	}
}

func TestShadowDeltaWithoutAReadableVersionStillTriggersAGet(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent := shadowAgent(mqtt, &fakeLan{}, true)

	boxAgent.handleMessage(context.Background(), boxAgent.shadow.UpdateDelta, []byte(`{"state":{"adapters":null}}`))

	if published := mqtt.publishes(); len(published) != 1 {
		t.Fatalf("an unreadable delta must fall back to a full get: %+v", published)
	}
}

func TestApplyDesiredRejectsACredentialsVersionThatIsNotAnInteger(t *testing.T) {
	for _, version := range []string{`1.5`, `"2"`, `true`} {
		boxAgent := shadowAgent(&fakeMQTT{}, &fakeLan{}, true)
		raw := `{"schemaVersion":1,"configVersion":3,"siteId":"` + testkit.SiteID + `","credentialsVersion":` + version + `}`
		if err := boxAgent.applyDesired(context.Background(), json.RawMessage(raw)); err == nil || boxAgent.config.Load().ConfigVersion != 0 {
			t.Errorf("%s: the whole document must be rejected, got %v", version, err)
		}
	}
}
