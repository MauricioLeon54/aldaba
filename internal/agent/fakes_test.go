package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/environment"
	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

var silentLogger = slog.New(slog.NewJSONHandler(io.Discard, nil))

type recordedPublish struct {
	topic   string
	payload string
}

// fakeMQTT records what the agent would have sent to the broker.
type fakeMQTT struct {
	mu              sync.Mutex
	published       []recordedPublish
	subscribed      []string
	unsubscribed    []string
	publishFailed   error
	subscribeFailed error
}

func (fake *fakeMQTT) PublishJSON(_ context.Context, topic string, payload any) error {
	if fake.publishFailed != nil {
		return fake.publishFailed
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.published = append(fake.published, recordedPublish{topic: topic, payload: string(encoded)})
	return nil
}

func (fake *fakeMQTT) Subscribe(_ context.Context, topics ...string) error {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.subscribeFailed != nil {
		return fake.subscribeFailed
	}
	fake.subscribed = append(fake.subscribed, topics...)
	return nil
}

func (fake *fakeMQTT) Unsubscribe(_ context.Context, topics ...string) error {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.unsubscribed = append(fake.unsubscribed, topics...)
	return nil
}

func (fake *fakeMQTT) publishes() []recordedPublish {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]recordedPublish(nil), fake.published...)
}

func decodeJSON(t *testing.T, payload string) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(payload), &decoded); err != nil {
		t.Fatalf("not JSON: %s", payload)
	}
	return decoded
}

func testEnv() environment.Settings {
	return environment.Settings{Profile: testkit.Profile, Stage: "dev", Serial: "0200c0ffee01"}
}

func requestTopicOf(site string, adapter string) string {
	return "demo/dev/site/" + site + "/" + adapter + "/request"
}

// fakeDevice is the one local device the simulated product talks to, through the adapter it returns.
type fakeDevice struct {
	isDown     atomic.Bool
	configured atomic.Int32
	running    atomic.Int32
	calls      atomic.Int32
	emitter    chan adapter.Emit
	access     adapter.Access
	handle     func(ctx context.Context, request adapter.Request) (any, error)
}

type fakeService struct{ device *fakeDevice }

func (service fakeService) Handle(ctx context.Context, request adapter.Request) (any, error) {
	service.device.calls.Add(1)
	if service.device.handle != nil {
		return service.device.handle(ctx, request)
	}
	return map[string]string{"echo": request.Operation}, nil
}

func (service fakeService) Check(context.Context) []adapter.DeviceHealth {
	return []adapter.DeviceHealth{{ID: "d1", Reachable: !service.device.isDown.Load(), Latency: time.Millisecond}}
}

func (service fakeService) Run(ctx context.Context, emit adapter.Emit) error {
	service.device.running.Add(1)
	defer service.device.running.Add(-1)
	select {
	case service.device.emitter <- emit:
	case <-ctx.Done():
	}
	<-ctx.Done()
	return nil
}

func (device *fakeDevice) adapter(name string) adapter.Adapter {
	device.emitter = make(chan adapter.Emit, 8)
	return adapter.Adapter{Name: name, Operations: []string{"ping", "pay"}, Configure: func(settings json.RawMessage, access adapter.Access) (adapter.Service, error) {
		var parsed struct{ Host string }
		if json.Unmarshal(settings, &parsed) != nil || parsed.Host == "" {
			return nil, errors.New("host is required")
		}
		device.configured.Add(1)
		device.access = access
		return fakeService{device: device}, nil
	}}
}

// applyJSON applies a desired document and fails the test if it is refused.
func applyJSON(t *testing.T, boxAgent *agent, raw string) {
	t.Helper()
	if err := boxAgent.applyDesired(t.Context(), json.RawMessage(raw)); err != nil {
		t.Fatal(err)
	}
}

func assignedJSON(configVersion int, site string) string {
	return fmt.Sprintf(`{"schemaVersion":1,"configVersion":%d,"siteId":%q,"adapters":{"printer":{"host":"192.168.1.100"}}}`, configVersion, site)
}

// assignedAgent is a box on SiteID with one simulated device.
func assignedAgent(t *testing.T, mqtt *fakeMQTT, system agentSystem) (*agent, *fakeDevice) {
	t.Helper()
	device := &fakeDevice{}
	boxAgent := newAgent(testEnv(), silentLogger, mqtt, system, []adapter.Adapter{device.adapter("printer")})
	applyJSON(t, boxAgent, assignedJSON(1, testkit.SiteID))
	return boxAgent, device
}
