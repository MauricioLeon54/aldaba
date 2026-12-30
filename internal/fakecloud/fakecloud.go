// Package fakecloud is a stand-in for AWS IoT Core and a product's server, for tests: a real MQTT 5
// broker over mutual TLS that registers a box, configures it and commands it. It enforces the policies
// of deploy/aws/stage.yml and checks every message against contract/schema.
package fakecloud

import (
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	ProductID = "demo"
	Stage     = "dev"
	Serial    = "0200c0ffee01"
	Thing     = "demo-dev-box-0200c0ffee01"
	SiteID    = "11111111-2222-3333-4444-555555555555"
	Password  = "pw-9f3c1e"
)

// Message is one publish the cloud received.
type Message struct {
	Topic   string
	Payload string
}

// Cloud is the simulated account.
type Cloud struct {
	mochi.HookBase
	Address string

	broker       *mochi.Server
	schemas      map[string]*jsonschema.Schema
	devicePolicy policy
	claimPolicy  policy
	caPEM        []byte
	caCert       *x509.Certificate
	caKey        *ecdsa.PrivateKey

	mu          sync.Mutex
	registered  bool
	siteID      string
	desired     string
	job         string
	jobDocument map[string]string
	issued      int
	received    []Message
	problems    []string
	// sites is the siteId each connection opened with: AWS does not read a later change.
	sites map[string]string
}

// Start runs a cloud that knows the box's serial and has it assigned to SiteID with this configuration.
// The test fails if the box goes outside its permissions or sends a message off the contract.
func Start(t testing.TB, desired string) *Cloud {
	t.Helper()
	fake := &Cloud{registered: true, siteID: SiteID, sites: map[string]string{}, schemas: CompileSchemas(t)}
	var err error
	if fake.devicePolicy, err = RenderPolicy("DevicePolicy", ProductID, Stage); err != nil {
		t.Fatal(err)
	}
	if fake.claimPolicy, err = RenderPolicy("ClaimPolicy", ProductID, Stage); err != nil {
		t.Fatal(err)
	}
	fake.Configure(t, desired)
	fake.createAuthority(t)

	certificate, key := fake.issue("broker")
	pair, err := tls.X509KeyPair(certificate, key)
	if err != nil {
		t.Fatal(err)
	}
	clients := x509.NewCertPool()
	clients.AddCert(fake.caCert)
	fake.broker = mochi.New(&mochi.Options{InlineClient: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := fake.broker.AddHook(fake, nil); err != nil {
		t.Fatal(err)
	}
	listener := listeners.NewTCP(listeners.Config{ID: "tls", Address: "127.0.0.1:0", TLSConfig: &tls.Config{Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clients}})
	if err := fake.broker.AddListener(listener); err != nil {
		t.Fatal(err)
	}
	if err := fake.broker.Serve(); err != nil {
		t.Fatal(err)
	}
	fake.Address = listener.Address()
	t.Cleanup(func() {
		_ = fake.broker.Close()
		fake.mu.Lock()
		defer fake.mu.Unlock()
		for _, problem := range fake.problems {
			t.Error(problem)
		}
	})
	return fake
}

// PrepareBox writes what the office installs on a new box and returns the program's environment.
func (fake *Cloud) PrepareBox(t testing.TB, configDir string) map[string]string {
	t.Helper()
	claimCertificate, claimKey := fake.issue("claim")
	for name, contents := range map[string][]byte{"AmazonRootCA1.pem": fake.caPEM, "claim.pem.crt": claimCertificate, "claim.pem.key": claimKey} {
		if err := os.WriteFile(filepath.Join(configDir, name), contents, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return map[string]string{"ALDABA_STAGE": Stage, "ALDABA_MQTT_URL": "mqtts://" + fake.Address, "ALDABA_SERIAL": Serial, "ALDABA_CONFIG_DIR": configDir}
}

// Configure replaces the box's desired configuration and tells it, as the server does.
func (fake *Cloud) Configure(t testing.TB, desired string) {
	t.Helper()
	if err := Validate(fake.schemas["configuration"], []byte(desired)); err != nil {
		t.Fatalf("the test's own configuration is off the contract: %v", err)
	}
	fake.mu.Lock()
	fake.desired = desired
	fake.mu.Unlock()
	if fake.broker != nil {
		fake.send("$aws/things/"+Thing+"/shadow/name/config/update/delta", json.RawMessage(`{"state":`+desired+`}`))
	}
}

// SetRegistered decides if the server knows the box's serial.
func (fake *Cloud) SetRegistered(isRegistered bool) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.registered = isRegistered
}

// Issued is how many device certificates were created.
func (fake *Cloud) Issued() int {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return fake.issued
}

// Forget drops the received messages, so Await waits for new ones.
func (fake *Cloud) Forget() {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.received = nil
}

func (fake *Cloud) send(topic string, payload any) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		fake.report("send to %s: %v", topic, err)
		return
	}
	_ = fake.broker.Publish(topic, encoded, false, 1)
}

func (fake *Cloud) report(format string, arguments ...any) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.problems = append(fake.problems, fmt.Sprintf(format, arguments...))
}

// Request sends an operation to an adapter of the box's site.
func (fake *Cloud) Request(t testing.TB, adapter string, request string) {
	t.Helper()
	if err := Validate(fake.schemas["request"], []byte(request)); err != nil {
		t.Fatalf("the test's own request is off the contract: %v", err)
	}
	fake.send(fmt.Sprintf("%s/%s/site/%s/%s/request", ProductID, Stage, SiteID, adapter), json.RawMessage(request))
}

// Command queues an AWS IoT job. Its id is the operation.
func (fake *Cloud) Command(operation string) {
	fake.Job(operation, map[string]string{"operation": operation})
}

// Job queues an AWS IoT job with its document.
func (fake *Cloud) Job(jobID string, document map[string]string) {
	fake.mu.Lock()
	fake.job, fake.jobDocument = jobID, document
	fake.mu.Unlock()
	fake.send("$aws/things/"+Thing+"/jobs/notify-next", map[string]any{"execution": map[string]string{"jobId": jobID}})
}

// Await returns the first message whose topic ends in topicSuffix and that contains text.
func (fake *Cloud) Await(t testing.TB, topicSuffix string, text string) string {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if found := fake.find(topicSuffix, text); len(found) > 0 {
			return found[0]
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	t.Fatalf("nothing on …%s with %s\nreceived %+v\nproblems %v", topicSuffix, text, fake.received, fake.problems)
	return ""
}

// Count is how many messages match, as Await.
func (fake *Cloud) Count(topicSuffix string, text string) int {
	return len(fake.find(topicSuffix, text))
}

func (fake *Cloud) find(topicSuffix string, text string) []string {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	var found []string
	for _, message := range fake.received {
		if strings.HasSuffix(message.Topic, topicSuffix) && strings.Contains(message.Payload, text) {
			found = append(found, message.Payload)
		}
	}
	return found
}
