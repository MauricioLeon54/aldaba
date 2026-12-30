package agent

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/fakecloud"
	"github.com/MauricioLeon54/aldaba/internal/logring"
	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

// The life of a box, through its real entry point: it registers itself, takes its configuration and
// credentials, reports health, runs a request and a command, refuses what is not on the list, and
// after a restart comes back with the identity it already has. The simulated cloud enforces the
// deployed permissions and the contract, and fails the test if the box breaks either.
func TestASimulatedProductFromFirstBootToRestart(t *testing.T) {
	cloud := fakecloud.Start(t, credentialsJSON(3, testkit.SiteID, 1))
	configDir := t.TempDir()
	for name, value := range cloud.PrepareBox(t, configDir) {
		t.Setenv(name, value)
	}
	var logs lockedBuffer
	device := &fakeDevice{}
	start := func() chan int {
		exited := make(chan int, 1)
		adapters := []adapter.Adapter{device.adapter("printer")}
		go func() {
			exited <- run(testkit.Profile, adapters, slog.New(slog.NewJSONHandler(&logs, nil)), logring.New(recentLogLines))
		}()
		return exited
	}
	restart := func(exited chan int) {
		t.Helper()
		cloud.Command("restartAgent")
		select {
		case code := <-exited:
			if code != 0 {
				t.Fatalf("exit code %d: %s", code, logs.String())
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("the box did not stop: %s", logs.String())
		}
	}

	exited := start()
	cloud.Await(t, "/shadow/name/config/update", `"appliedConfigVersion":3,"applyError":null`)
	cloud.Await(t, "/telemetry", `"devices":[{"id":"d1","reachable":true`)
	if _, err := os.Stat(filepath.Join(configDir, "claim.pem.key")); !os.IsNotExist(err) {
		t.Error("the claim key must be deleted once the box has its own identity")
	}
	for deadline := time.Now().Add(5 * time.Second); device.access.Credentials() == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the credentials never arrived")
		}
	}

	cloud.Request(t, "printer", `{"requestId":"r1","operation":"ping","body":{}}`)
	cloud.Await(t, "/printer/response", `{"requestId":"r1","outcome":"DELIVERED","result":{"echo":"ping"}`)
	cloud.Request(t, "printer", `{"requestId":"r2","operation":"openShell","body":{}}`)
	cloud.Await(t, "/printer/response", `{"requestId":"r2","outcome":"REJECTED_OPERATION"`)
	cloud.Command("checkDevices")
	cloud.Await(t, "/jobs/checkDevices/update", `"printer":"d1 reachable in 1 ms"`)
	cloud.Command("collectDiagnostics")
	cloud.Await(t, "/jobs/collectDiagnostics/update", `"status":"SUCCEEDED"`)
	cloud.Command("runShell")
	cloud.Await(t, "/jobs/runShell/update", `"attempted":"false"`)
	restart(exited)

	cloud.Forget()
	exited = start()
	cloud.Await(t, "/shadow/name/config/update", `"appliedConfigVersion":3`)
	restart(exited)

	if cloud.Issued() != 1 {
		t.Errorf("%d certificates issued: a restart must keep the identity", cloud.Issued())
	}
	if output := logs.String(); strings.Contains(output, fakecloud.Password) || strings.Contains(output, "PRIVATE KEY") {
		t.Error("the log carries a secret")
	}
}

// lockedBuffer is a log sink the box's goroutines can write to while the test reads it.
type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (sink *lockedBuffer) Write(line []byte) (int, error) {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return sink.buffer.Write(line)
}

func (sink *lockedBuffer) String() string {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return sink.buffer.String()
}
