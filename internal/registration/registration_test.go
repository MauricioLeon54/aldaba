package registration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/environment"
	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

type scriptedResponder struct {
	requests  map[string]string
	answers   map[string][]byte
	refusedOn string
}

func (responder *scriptedResponder) request(_ context.Context, topic string, payload any, acceptedTopic string, rejectedTopic string) ([]byte, error) {
	encoded, _ := json.Marshal(payload)
	responder.requests[topic] = string(encoded)
	if topic == responder.refusedOn {
		return nil, fmt.Errorf("%w: {\"statusCode\":403}", errRefused)
	}
	return responder.answers[acceptedTopic], nil
}

const createdAnswer = `{"certificateId":"abc","certificatePem":"-----BEGIN CERTIFICATE-----\nx\n-----END CERTIFICATE-----\n","privateKey":"-----BEGIN RSA PRIVATE KEY-----\ny\n-----END RSA PRIVATE KEY-----\n","certificateOwnershipToken":"token-1"}`

func TestProvisioningTopicsFollowTheTemplateName(t *testing.T) {
	topics := buildTopics(testkit.Profile.ProvisioningTemplate("dev"))
	if topics.register != "$aws/provisioning-templates/demo-dev-box/provision/json" || topics.createAccepted != "$aws/certificates/create/json/accepted" {
		t.Fatalf("unexpected topics: %+v", topics)
	}
}

func TestProvisionByClaimCreatesThenRegistersWithTheSerial(t *testing.T) {
	topics := buildTopics(testkit.Profile.ProvisioningTemplate("dev"))
	responder := &scriptedResponder{requests: map[string]string{}, answers: map[string][]byte{
		topics.createAccepted:   []byte(createdAnswer),
		topics.registerAccepted: []byte(`{"deviceConfiguration":{},"thingName":"demo-dev-box-0200c0ffee01"}`),
	}}

	credentials, err := provisionByClaim(context.Background(), responder, topics, "0200c0ffee01")

	if err != nil {
		t.Fatal(err)
	}
	if responder.requests[topics.register] != `{"certificateOwnershipToken":"token-1","parameters":{"SerialNumber":"0200c0ffee01"}}` {
		t.Errorf("unexpected RegisterThing request: %s", responder.requests[topics.register])
	}
	if credentials.thingName != "demo-dev-box-0200c0ffee01" || credentials.certificateID != "abc" || !strings.Contains(credentials.privateKey, "PRIVATE KEY") {
		t.Errorf("unexpected credentials: %+v", credentials)
	}
}

func TestProvisionByClaimReportsARefusal(t *testing.T) {
	topics := buildTopics(testkit.Profile.ProvisioningTemplate("dev"))
	responder := &scriptedResponder{requests: map[string]string{}, refusedOn: topics.register, answers: map[string][]byte{topics.createAccepted: []byte(createdAnswer)}}

	_, err := provisionByClaim(context.Background(), responder, topics, "0200c0ffee01")

	if !errors.Is(err, errRefused) {
		t.Fatalf("expected a refusal, got %v", err)
	}
}

func TestProvisionByClaimRejectsAnIncompleteCertificateAnswer(t *testing.T) {
	topics := buildTopics(testkit.Profile.ProvisioningTemplate("dev"))
	responder := &scriptedResponder{requests: map[string]string{}, answers: map[string][]byte{topics.createAccepted: []byte(`{"certificateId":"abc"}`)}}

	if _, err := provisionByClaim(context.Background(), responder, topics, "0200c0ffee01"); err == nil {
		t.Fatal("expected an error")
	}
	if _, isRegistered := responder.requests[topics.register]; isRegistered {
		t.Fatal("RegisterThing must not be called without a certificate")
	}
}

func TestStoreDeviceCredentialsWritesMode600AndDeletesTheClaimKey(t *testing.T) {
	env := environment.Settings{ConfigDir: t.TempDir()}
	if err := os.WriteFile(env.ClaimKeyPath(), []byte("claim"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := storeDeviceCredentials(env, deviceCredentials{certificatePem: "cert", privateKey: "key"}); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]string{env.DeviceCertPath(): "cert", env.DeviceKeyPath(): "key"} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", path, info, err)
		}
		if contents, _ := os.ReadFile(path); string(contents) != want {
			t.Errorf("%s holds %q", path, contents)
		}
	}
	if _, err := os.Stat(env.ClaimKeyPath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("claim key must be deleted: %v", err)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(env.ConfigDir, ".*")); len(leftovers) != 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}
}

func TestProvisioningBackoffDoublesUpToTenMinutes(t *testing.T) {
	backoff := firstProvisioningBackoff
	var schedule []time.Duration
	for range 7 {
		schedule = append(schedule, backoff)
		backoff = nextProvisioningBackoff(backoff)
	}
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	if fmt.Sprint(schedule) != fmt.Sprint(want) {
		t.Fatalf("got %v", schedule)
	}
}
