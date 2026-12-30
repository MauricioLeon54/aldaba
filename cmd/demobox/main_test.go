package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/fakecloud"
)

// paper is a network printer that keeps what it printed.
type paper struct {
	mu      sync.Mutex
	tickets []string
}

func (paper *paper) serve(t *testing.T, address string) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			ticket, _ := io.ReadAll(connection)
			_ = connection.Close()
			if len(ticket) > 0 {
				paper.mu.Lock()
				paper.tickets = append(paper.tickets, string(ticket))
				paper.mu.Unlock()
			}
		}
	}()
	return listener
}

func (paper *paper) printed() []string {
	paper.mu.Lock()
	defer paper.mu.Unlock()
	return slices.Clone(paper.tickets)
}

func privateAddress(t *testing.T) string {
	t.Helper()
	addresses, _ := net.InterfaceAddrs()
	for _, address := range addresses {
		if network, ok := address.(*net.IPNet); ok && network.IP.To4() != nil && network.IP.IsPrivate() {
			return network.IP.String()
		}
	}
	t.Skip("this machine has no private address, and a printer must have one")
	return ""
}

// The compiled program, as it would run on a box: first start, printing, a printer that is off, the
// process killed with a ticket waiting, and the restart. Linux only: it needs the boot clock, and on a
// Mac the printer would ask for the firewall's permission.
func TestTheRealProgramPrintsAcrossACrash(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
	host := privateAddress(t)
	program := filepath.Join(t.TempDir(), "demobox")
	if output, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	kitchen := &paper{}
	listener := kitchen.serve(t, host+":0")
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	configuration := func(version int) string {
		return fmt.Sprintf(`{"schemaVersion":1,"configVersion":%d,"siteId":%q,"adapters":{"printer":{"printers":[{"id":"kitchen","host":%q,"port":%s}]}}}`, version, fakecloud.SiteID, host, port)
	}
	cloud := fakecloud.Start(t, configuration(1))
	configDir := t.TempDir()
	environment := os.Environ()
	for name, value := range cloud.PrepareBox(t, configDir) {
		environment = append(environment, name+"="+value)
	}
	start := func() *exec.Cmd {
		command := exec.Command(program)
		command.Env = environment
		command.Stdout, command.Stderr = os.Stdout, os.Stderr
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
		return command
	}
	send := func(jobID string, ticket string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"jobId": jobID, "printerId": "kitchen", "ttlSec": 300, "data": base64.StdEncoding.EncodeToString([]byte(ticket))})
		cloud.Request(t, "printer", fmt.Sprintf(`{"requestId":"request-%s","operation":"print","body":%s}`, jobID, body))
		cloud.Await(t, "/printer/response", `"requestId":"request-`+jobID+`","outcome":"DELIVERED","result":{"jobId":"`+jobID+`"`)
	}

	running := start()
	cloud.Await(t, "/telemetry", `"id":"kitchen","reachable":true`)
	send("first", "\x1b@one\n")
	cloud.Await(t, "/printer/event", `"jobId":"first","printerId":"kitchen","result":"COMPLETED"`)

	_ = listener.Close()
	send("waiting", "\x1b@two\n")
	if err := running.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = running.Wait()
	kitchen.serve(t, host+":"+port)
	cloud.Forget()
	start()
	cloud.Await(t, "/printer/event", `"jobId":"waiting","printerId":"kitchen","result":"COMPLETED"`)

	time.Sleep(300 * time.Millisecond)
	if got := kitchen.printed(); !slices.Equal(got, []string{"\x1b@one\n", "\x1b@two\n"}) {
		t.Errorf("printed %q", got)
	}
	if count := cloud.Count("/printer/event", `"jobId":"first"`); count != 0 || cloud.Issued() != 1 {
		t.Errorf("a finished job was reported again (%d) or the box registered twice (%d)", count, cloud.Issued())
	}
	left, _ := filepath.Glob(filepath.Join(configDir, "data", fakecloud.SiteID, "printer", "*.bin"))
	if len(left) != 0 || strings.Contains(strings.Join(left, ""), "waiting") {
		t.Errorf("tickets left on the box: %v", left)
	}
}

// buildDemo compiles the program as a release of that version, for this system or another.
func buildDemo(t *testing.T, path string, version string, system string) {
	t.Helper()
	command := exec.Command("go", "build", "-trimpath", "-ldflags", "-X github.com/MauricioLeon54/aldaba/internal/version.Agent="+version, "-o", path, ".")
	command.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+system)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

// Real signed updates of the compiled program: a good one, one signed by somebody else and one that cannot
// start here. A loop restarts the program as the box's service manager does.
func TestTheRealProgramUpdatesItselfAndRefusesABadRelease(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
	cloud := fakecloud.Start(t, `{"schemaVersion":1,"configVersion":1}`)
	configDir, releases := t.TempDir(), t.TempDir()
	installed := filepath.Join(t.TempDir(), "demo-box")
	buildDemo(t, installed, "1.0.0", "linux")
	buildDemo(t, filepath.Join(releases, "good"), "1.1.0", "linux")
	buildDemo(t, filepath.Join(releases, "wrong-system"), "1.2.0", "darwin")

	serverTLS, authority := cloud.ServerTLS(t)
	server := httptest.NewUnstartedServer(http.FileServer(http.Dir(releases)))
	server.TLS = serverTLS
	server.StartTLS()
	defer server.Close()

	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	stranger, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	publicKey, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	write := func(name string, contents []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(configDir, name), contents, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	environment := os.Environ()
	for name, value := range cloud.PrepareBox(t, configDir) {
		environment = append(environment, name+"="+value)
	}
	write("release.pub.pem", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicKey}))
	write("test-authority.pem", authority)
	environment = append(environment, "SSL_CERT_FILE="+filepath.Join(configDir, "test-authority.pem"))
	update := func(jobID string, file string, version string, signer *ecdsa.PrivateKey) {
		t.Helper()
		contents, err := os.ReadFile(filepath.Join(releases, file))
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(contents)
		signature, _ := ecdsa.SignASN1(rand.Reader, signer, digest[:])
		cloud.Job(jobID, map[string]string{"operation": "updateAgent", "version": version, "url": server.URL + "/" + file, "sha256": hex.EncodeToString(digest[:]), "signature": base64.StdEncoding.EncodeToString(signature)})
	}

	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for ctx.Err() == nil {
			command := exec.CommandContext(ctx, installed)
			command.Env = environment
			command.Stdout, command.Stderr = os.Stdout, os.Stderr
			_ = command.Run()
			time.Sleep(100 * time.Millisecond)
		}
	}()
	defer func() { stop(); <-stopped }()

	cloud.Await(t, "/telemetry", `"agentVersion":"1.0.0"`)
	update("update-1", "good", "1.1.0", stranger)
	cloud.Await(t, "/jobs/update-1/update", `signature does not verify`)
	update("update-2", "good", "1.1.0", key)
	cloud.Await(t, "/jobs/update-2/update", `"status":"SUCCEEDED","statusDetails":{"version":"1.1.0"}`)
	cloud.Await(t, "/telemetry", `"agentVersion":"1.1.0"`)
	update("update-3", "wrong-system", "1.2.0", key)
	cloud.Await(t, "/jobs/update-3/update", `does not start on this box`)
	update("update-4", "good", "9.9.9", key)
	cloud.Await(t, "/jobs/update-4/update", `\"demo-box 1.1.0\", not \"demo-box 9.9.9\"`)

	cloud.Forget()
	cloud.Command("checkDevices")
	cloud.Await(t, "/jobs/checkDevices/update", "no device is configured")
	if output, err := exec.Command(installed, "-version").Output(); err != nil || strings.TrimSpace(string(output)) != "demo-box 1.1.0" {
		t.Errorf("installed: %s %v", output, err)
	}
}

// A box switched on before the office registers it gets in by itself. The retry takes 30 seconds, so
// this also proves the wait does not hammer the cloud.
func TestABoxRegisteredLateGetsInByItself(t *testing.T) {
	if runtime.GOOS != "linux" || testing.Short() {
		t.Skip("slow, Linux only")
	}
	program := filepath.Join(t.TempDir(), "demobox")
	if output, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	cloud := fakecloud.Start(t, `{"schemaVersion":1,"configVersion":1}`)
	cloud.SetRegistered(false)
	command := exec.Command(program)
	command.Env = os.Environ()
	for name, value := range cloud.PrepareBox(t, t.TempDir()) {
		command.Env = append(command.Env, name+"="+value)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	cloud.Await(t, "/provision/json", "SerialNumber")
	cloud.SetRegistered(true)
	time.Sleep(20 * time.Second)
	if cloud.Issued() != 1 {
		t.Fatalf("%d attempts in 20 seconds", cloud.Issued())
	}
	cloud.Await(t, "/telemetry", `"adapters":[]`)
}
