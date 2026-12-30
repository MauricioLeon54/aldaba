package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/breakglass"
	"github.com/MauricioLeon54/aldaba/internal/host"
	"github.com/MauricioLeon54/aldaba/internal/job"
	"github.com/MauricioLeon54/aldaba/internal/logring"
	"github.com/MauricioLeon54/aldaba/internal/release"
	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

func jobAgent(mqtt *fakeMQTT, runner *testkit.RecordingRunner) (*agent, *atomic.Int32) {
	var exitCode atomic.Int32
	exitCode.Store(-1)
	boxAgent := newAgent(testEnv(), silentLogger, mqtt, agentSystem{
		host:      host.Reader{Root: "../host/testdata/glinet"},
		runner:    runner,
		updates:   &release.Guard{},
		recentLog: logring.New(recentLogLines),
		shutdown:  func(code int) { exitCode.Store(int32(code)) },
	}, []adapter.Adapter{(&fakeDevice{}).adapter("printer")})
	return boxAgent, &exitCode
}

func startNextAccepted(jobID string, document string, statusDetails string) []byte {
	return []byte(`{"execution":{"jobId":"` + jobID + `","status":"QUEUED","statusDetails":` + statusDetails + `,"jobDocument":` + document + `}}`)
}

func lastJobUpdate(t *testing.T, mqtt *fakeMQTT, jobID string) map[string]any {
	t.Helper()
	topic := "$aws/things/demo-dev-box-0200c0ffee01/jobs/" + jobID + "/update"
	var last map[string]any
	for _, published := range mqtt.publishes() {
		if published.topic == topic {
			last = decodeJSON(t, published.payload)
		}
	}
	if last == nil {
		t.Fatalf("no update for %s: %+v", jobID, mqtt.publishes())
	}
	return last
}

func TestJobDispatch(t *testing.T) {
	cases := []struct {
		name          string
		document      string
		statusDetails string
		config        string
		wantStatus    string
		wantDetails   map[string]string
		wantCommands  []string
		wantExitCode  int32
	}{
		{name: "unknown operation is rejected", document: `{"operation":"runShell"}`, wantStatus: "FAILED", wantDetails: map[string]string{"attempted": "false"}, wantExitCode: -1},
		{name: "restartAgent succeeds then exits", document: `{"operation":"restartAgent"}`, wantStatus: "SUCCEEDED", wantExitCode: 0},
		{name: "closeBreakGlass with nothing open", document: `{"operation":"closeBreakGlass"}`, wantStatus: "SUCCEEDED", wantDetails: map[string]string{"wasOpen": "false"}, wantExitCode: -1},
		{name: "openBreakGlass without a key is rejected", document: `{"operation":"openBreakGlass","tunnelId":"t"}`, wantStatus: "FAILED", wantDetails: map[string]string{"attempted": "false"}, wantExitCode: -1},
		{name: "checkDevices without a device fails", document: `{"operation":"checkDevices"}`, wantStatus: "FAILED", wantDetails: map[string]string{"reason": "no device is configured"}, wantExitCode: -1},
		{name: "checkDevices reports each device", document: `{"operation":"checkDevices"}`, config: assignedJSON(1, testkit.SiteID), wantStatus: "SUCCEEDED", wantDetails: map[string]string{"printer": "d1 reachable in 1 ms"}, wantExitCode: -1},
		{name: "reboot records the stage then reboots", document: `{"operation":"reboot"}`, wantStatus: "IN_PROGRESS", wantDetails: map[string]string{"stage": "rebooting"}, wantCommands: []string{"reboot"}, wantExitCode: -1},
		{name: "reboot succeeds after the reboot", document: `{"operation":"reboot"}`, statusDetails: `{"stage":"rebooting"}`, wantStatus: "SUCCEEDED", wantDetails: map[string]string{"uptimeSec": "1234"}, wantExitCode: -1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			mqtt := &fakeMQTT{}
			runner := &testkit.RecordingRunner{}
			boxAgent, exitCode := jobAgent(mqtt, runner)
			if testCase.config != "" {
				applyJSON(t, boxAgent, testCase.config)
			}
			statusDetails := testCase.statusDetails
			if statusDetails == "" {
				statusDetails = "{}"
			}

			boxAgent.handleMessage(context.Background(), boxAgent.jobs.StartNextAccepted, startNextAccepted("job-1", testCase.document, statusDetails))

			update := lastJobUpdate(t, mqtt, "job-1")
			if update["status"] != testCase.wantStatus {
				t.Fatalf("status %v, want %s", update["status"], testCase.wantStatus)
			}
			details, _ := update["statusDetails"].(map[string]any)
			for key, want := range testCase.wantDetails {
				if details[key] != want {
					t.Errorf("statusDetails[%s] = %v, want %s", key, details[key], want)
				}
			}
			if strings.Join(runner.Commands, ",") != strings.Join(testCase.wantCommands, ",") {
				t.Errorf("commands %v, want %v", runner.Commands, testCase.wantCommands)
			}
			if exitCode.Load() != testCase.wantExitCode {
				t.Errorf("exit code %d, want %d", exitCode.Load(), testCase.wantExitCode)
			}
		})
	}
}

func TestAJobDeliveredTwiceRunsOnce(t *testing.T) {
	mqtt := &fakeMQTT{}
	runner := &testkit.RecordingRunner{}
	boxAgent, _ := jobAgent(mqtt, runner)
	message := startNextAccepted("job-2", `{"operation":"reboot"}`, "{}")

	boxAgent.handleMessage(context.Background(), boxAgent.jobs.StartNextAccepted, message)
	boxAgent.handleMessage(context.Background(), boxAgent.jobs.StartNextAccepted, message)

	if len(runner.Commands) != 1 {
		t.Fatalf("reboot ran %d times", len(runner.Commands))
	}
}

func TestNotifyNextAsksForTheJob(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent, _ := jobAgent(mqtt, &testkit.RecordingRunner{})

	boxAgent.handleMessage(context.Background(), boxAgent.jobs.NotifyNext, []byte(`{"timestamp":1}`))
	boxAgent.handleMessage(context.Background(), boxAgent.jobs.NotifyNext, []byte(`{"timestamp":2,"execution":{"jobId":"j"}}`))

	if published := mqtt.publishes(); len(published) != 1 || published[0].topic != "$aws/things/demo-dev-box-0200c0ffee01/jobs/start-next" {
		t.Fatalf("unexpected publishes: %+v", published)
	}
}

func TestCollectDiagnosticsIsBounded(t *testing.T) {
	runner := &testkit.RecordingRunner{Outputs: map[string]string{
		"ip route":            strings.Repeat("default via 192.168.3.1 dev eth0\n", 200),
		"ip -4 addr":          "inet 192.168.8.1/24 brd 192.168.8.255 scope global br-lan",
		"df -k /overlay /tmp": "Filesystem 1K-blocks Used Available",
	}}
	boxAgent, _ := jobAgent(&fakeMQTT{}, runner)
	for index := range 100 {
		_, _ = boxAgent.recentLog.Write([]byte(strings.Repeat("x", 90) + string(rune('a'+index%26)) + "\n"))
	}

	details := boxAgent.collectDiagnostics(context.Background())

	total := 0
	for key, value := range details {
		if len(value) > job.MaxDetailBytes {
			t.Errorf("%s is %d bytes", key, len(value))
		}
		total += len(key) + len(value)
	}
	if total > maxDiagnosticsBytes {
		t.Errorf("total %d bytes", total)
	}
	for _, key := range []string{"routes", "interfaces", "storage", "temperature", "recentLog", "configVersion"} {
		if _, ok := details[key]; !ok {
			t.Errorf("missing %s", key)
		}
	}
	if details["temperature"] != "45504 mC" || strings.Count(details["recentLog"], "\n") > recentLogLines-1 {
		t.Errorf("unexpected details: %q / %d log lines", details["temperature"], strings.Count(details["recentLog"], "\n")+1)
	}
}

// Distinctive stand-ins for everything secret a box holds at once, so a test can prove where each
// never goes.
const (
	secretResult      = "device-result-5e2a"
	secretCardUID     = "A1B2C3D4"
	secretTunnelToken = "AQGAAXiVzSmRL1VaJ22G7eRb-test-token"
	secretEnvLine     = "ALDABA_MQTT_URL=mqtts://env-line-4f7.example"
	secretDeviceKey   = "-----BEGIN EC PRIVATE KEY-----\ndevice-key-8b1\n-----END EC PRIVATE KEY-----"
	secretDeviceCert  = "-----BEGIN CERTIFICATE-----\ndevice-cert-3d9\n-----END CERTIFICATE-----"
)

// agentHoldingSecrets is an assigned box that, at the same moment, has its key material and box.env on
// disk, holds its site's credentials and a break-glass tunnel token, and has just run a request whose
// body and result carry business data. Its logger writes into recentLog exactly as run wires it, so
// whatever the agent logs is what collectDiagnostics could leak.
func agentHoldingSecrets(t *testing.T, mqtt *fakeMQTT) *agent {
	t.Helper()
	env := testEnv()
	env.ConfigDir = t.TempDir()
	for name, content := range map[string]string{"box.env": secretEnvLine, "device.pem.key": secretDeviceKey, "device.pem.crt": secretDeviceCert, "claim.pem.key": secretDeviceKey} {
		if err := os.WriteFile(filepath.Join(env.ConfigDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recentLog := logring.New(recentLogLines)
	device := &fakeDevice{handle: func(context.Context, adapter.Request) (any, error) { return secretResult, nil }}
	boxAgent := newAgent(env, slog.New(slog.NewJSONHandler(recentLog, nil)), mqtt, agentSystem{
		host:      host.Reader{Root: "../host/testdata/glinet"},
		runner:    &testkit.RecordingRunner{},
		updates:   &release.Guard{},
		recentLog: recentLog,
		shutdown:  func(int) {},
	}, []adapter.Adapter{device.adapter("printer")})
	ctx := t.Context()

	applyJSON(t, boxAgent, credentialsJSON(3, testkit.SiteID, 2))
	boxAgent.handleMessage(ctx, credentialsAnswerTopic, credentialsAnswerFor(latestCredentialsRequest(t, mqtt), 2, "operator", "pw-9f3c1e"))
	boxAgent.handleMessage(ctx, breakglass.NotifyTopic(testkit.Thing), []byte(`{"clientAccessToken":"`+secretTunnelToken+`","clientMode":"destination","region":"us-east-1","services":["SSH"]}`))
	boxAgent.handleMessage(ctx, requestTopicOf(testkit.SiteID, "printer"), []byte(`{"requestId":"r1","operation":"ping","body":{"card":"`+secretCardUID+`"}}`))

	holdsToken := strings.Contains(strings.Join(recentLog.Lines(), ""), "box.tunnel_notify_received")
	if device.access.Credentials() == nil || !holdsToken || boxAgent.counters.Delivered.Load() != 1 {
		t.Fatal("the fixture must actually hold the credentials and the tunnel token, and have run a request")
	}
	return boxAgent
}

// assertCarriesNoSecret fails if output holds anything secret or any business data the box has seen.
func assertCarriesNoSecret(t *testing.T, what string, output string) {
	t.Helper()
	for _, secret := range []string{"pw-9f3c1e", "operator", "Basic ", secretTunnelToken, secretResult, secretCardUID, secretEnvLine, "env-line-4f7", "PRIVATE KEY", "CERTIFICATE", "device-key-8b1", "device-cert-3d9"} {
		if strings.Contains(output, secret) {
			t.Errorf("%s carries %q: %s", what, secret, output)
		}
	}
}

func TestCollectDiagnosticsNeverCarriesConfigFilesKeysCredentialsOrTokens(t *testing.T) {
	boxAgent := agentHoldingSecrets(t, &fakeMQTT{})
	if len(boxAgent.recentLog.Lines()) == 0 {
		t.Fatal("the agent's log must reach recentLog, or this test proves nothing about it")
	}

	details := boxAgent.collectDiagnostics(context.Background())

	encoded, _ := json.Marshal(details)
	assertCarriesNoSecret(t, "collectDiagnostics", string(encoded))
}

func TestBoundDiagnosticsShrinksTheLargestValuesAndKeepsTheLogTail(t *testing.T) {
	details := map[string]string{
		"recentLog": strings.Repeat("old\n", 400) + "newest",
		"routes":    strings.Repeat("r", 3000),
		"storage":   "small",
	}
	bounded := boundDiagnostics(details, 1024, 1500)

	total := 0
	for key, value := range bounded {
		total += len(key) + len(value)
	}
	if total > 1500 || bounded["storage"] != "small" || !strings.HasSuffix(bounded["recentLog"], "newest") {
		t.Fatalf("unexpected bounded diagnostics (total %d): %v", total, bounded)
	}
}

func TestAPendingUpdateOutcomeIsReportedBeforeSubscribing(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent, _ := jobAgent(mqtt, &testkit.RecordingRunner{})
	boxAgent.updates = &release.Guard{StatePath: t.TempDir() + "/update-state.json", State: &release.UpdateState{JobID: "job-9", Version: "0.1.0", RolledBack: true, Reason: "version 0.2.0 did not connect within 120 s"}}

	boxAgent.onConnected(context.Background())

	published := mqtt.publishes()
	if len(published) == 0 || published[0].topic != "$aws/things/demo-dev-box-0200c0ffee01/jobs/job-9/update" || !strings.Contains(published[0].payload, `"status":"FAILED"`) || !strings.Contains(published[0].payload, "did not connect") {
		t.Fatalf("the FAILED report must go first: %+v", published)
	}
	if boxAgent.updates.PendingJobID() != "" {
		t.Error("the state must be cleared once reported")
	}
	// start-next may still hand the same execution back; it must not be run again.
	boxAgent.updates.State = &release.UpdateState{JobID: "job-9"}
	before := len(mqtt.publishes())
	boxAgent.handleMessage(context.Background(), boxAgent.jobs.StartNextAccepted, startNextAccepted("job-9", `{"operation":"restartAgent"}`, "{}"))
	if len(mqtt.publishes()) != before {
		t.Error("a job the guard answers must not be dispatched")
	}
}

// A command queued while the box was offline is not lost. IoT keeps the
// execution QUEUED; on every reconnection the agent subscribes to its job topics and asks for the
// next execution, and what start-next hands back runs and is reported.
func TestACommandQueuedWhileOfflineRunsOnReconnect(t *testing.T) {
	mqtt := &fakeMQTT{}
	runner := &testkit.RecordingRunner{}
	boxAgent, _ := jobAgent(mqtt, runner)

	boxAgent.onDisconnected()
	boxAgent.onConnected(context.Background())

	subscribedToJobs := false
	for _, topic := range mqtt.subscribed {
		if topic == boxAgent.jobs.StartNextAccepted {
			subscribedToJobs = true
		}
	}
	if !subscribedToJobs {
		t.Fatalf("reconnecting must resubscribe to start-next/accepted: %+v", mqtt.subscribed)
	}
	askedForNext := false
	for _, published := range mqtt.publishes() {
		if published.topic == "$aws/things/demo-dev-box-0200c0ffee01/jobs/start-next" {
			askedForNext = true
		}
	}
	if !askedForNext {
		t.Fatalf("reconnecting must ask IoT for the queued execution: %+v", mqtt.publishes())
	}

	boxAgent.handleMessage(context.Background(), boxAgent.jobs.StartNextAccepted, startNextAccepted("job-offline", `{"operation":"checkDevices"}`, "{}"))

	if status := lastJobUpdate(t, mqtt, "job-offline")["status"]; status != "SUCCEEDED" && status != "FAILED" {
		t.Fatalf("the queued command must run and report a final status, got %v", status)
	}
}
