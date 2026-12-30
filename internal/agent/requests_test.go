package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/broker"
	"github.com/MauricioLeon54/aldaba/internal/site"
	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

func lastResponse(t *testing.T, mqtt *fakeMQTT) map[string]any {
	t.Helper()
	var last map[string]any
	for _, published := range mqtt.publishes() {
		if strings.HasSuffix(published.topic, "/response") {
			last = decodeJSON(t, published.payload)
		}
	}
	return last
}

func TestARequestEndsInOneOfTheContractsOutcomes(t *testing.T) {
	cases := []struct {
		name      string
		operation string
		handle    func(ctx context.Context, request adapter.Request) (any, error)
		want      string
		wantText  string
		wantCalls int32
	}{
		{"delivered", "ping", nil, "DELIVERED", "", 1},
		{"an operation off the list never reaches the adapter", "openShell", nil, "REJECTED_OPERATION", "unsupported operation", 0},
		{"refused by the adapter", "pay", func(context.Context, adapter.Request) (any, error) {
			return nil, fmt.Errorf("%w: no amount", adapter.ErrRejected)
		}, "REJECTED_OPERATION", "no amount", 1},
		{"a failure is not retried", "pay", func(context.Context, adapter.Request) (any, error) { return nil, errors.New("connection refused") }, "CHANNEL_ERROR", "connection refused", 1},
		{"a timeout is not retried", "pay", func(ctx context.Context, _ adapter.Request) (any, error) { <-ctx.Done(); return nil, ctx.Err() }, "CHANNEL_TIMEOUT", "", 1},
		{"a result over the broker's limit", "ping", func(context.Context, adapter.Request) (any, error) {
			return strings.Repeat("x", broker.MaxMessageBytes), nil
		}, "CHANNEL_ERROR", "too large", 1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			mqtt := &fakeMQTT{}
			boxAgent, device := assignedAgent(t, mqtt, agentSystem{})
			device.handle = testCase.handle

			boxAgent.handleMessage(t.Context(), requestTopicOf(testkit.SiteID, "printer"), []byte(`{"requestId":"r1","operation":"`+testCase.operation+`","body":{},"timeoutMs":50}`))

			response := lastResponse(t, mqtt)
			message, _ := response["message"].(string)
			if response["requestId"] != "r1" || response["outcome"] != testCase.want || !strings.Contains(message, testCase.wantText) || device.calls.Load() != testCase.wantCalls {
				t.Fatalf("%d calls, response %v", device.calls.Load(), response)
			}
		})
	}
}

func TestARepeatedRequestRunsOnce(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent, device := assignedAgent(t, mqtt, agentSystem{})
	message := []byte(`{"requestId":"r1","operation":"pay","body":{}}`)

	var deliveries sync.WaitGroup
	for range 10 {
		deliveries.Go(func() { boxAgent.handleMessage(t.Context(), requestTopicOf(testkit.SiteID, "printer"), message) })
	}
	deliveries.Wait()

	if device.calls.Load() != 1 {
		t.Fatalf("the payment ran %d times", device.calls.Load())
	}
}

func TestARequestForAnotherOrAPreviousSiteIsDropped(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent, device := assignedAgent(t, mqtt, agentSystem{})
	send := func(topic string, id string) {
		boxAgent.handleMessage(t.Context(), topic, []byte(`{"requestId":"`+id+`","operation":"pay","body":{}}`))
	}

	send(requestTopicOf(testkit.OtherSiteID, "printer"), "r1")
	send(requestTopicOf(testkit.SiteID, "gate"), "r2")
	send("other/dev/site/"+testkit.SiteID+"/printer/request", "r3")
	applyJSON(t, boxAgent, assignedJSON(2, testkit.OtherSiteID))
	send(requestTopicOf(testkit.SiteID, "printer"), "r4")

	if device.calls.Load() != 0 || lastResponse(t, mqtt) != nil {
		t.Fatalf("%d calls, %v", device.calls.Load(), lastResponse(t, mqtt))
	}
}

func TestAnUnchangedAdapterKeepsRunningAcrossConfigurations(t *testing.T) {
	boxAgent, device := assignedAgent(t, &fakeMQTT{}, agentSystem{})
	<-device.emitter

	// Another version, other key order and spaces, same settings.
	applyJSON(t, boxAgent, `{"configVersion":2,"schemaVersion":1,"telemetryIntervalSec":30,"adapters":{"printer":{ "host" : "192.168.1.100" }},"siteId":"`+testkit.SiteID+`"}`)
	if device.configured.Load() != 1 || device.running.Load() != 1 {
		t.Fatalf("configured %d times, %d running: an unchanged adapter must keep its queue", device.configured.Load(), device.running.Load())
	}

	applyJSON(t, boxAgent, assignedJSON(3, testkit.OtherSiteID))
	<-device.emitter
	if device.configured.Load() != 2 || device.running.Load() != 1 {
		t.Fatalf("configured %d times, %d running: another site must replace the service", device.configured.Load(), device.running.Load())
	}

	applyJSON(t, boxAgent, `{"schemaVersion":1,"configVersion":4}`)
	if device.running.Load() != 0 {
		t.Fatal("an unassigned box must run nothing")
	}
}

func TestAnAdapterEmitsEventsToItsOwnSite(t *testing.T) {
	mqtt := &fakeMQTT{}
	_, device := assignedAgent(t, mqtt, agentSystem{})
	emit := <-device.emitter
	occurredAt := time.Date(2026, 12, 30, 18, 0, 0, 0, time.UTC)

	if err := emit(t.Context(), "reading-1", occurredAt, map[string]float64{"celsius": -18.5}); err != nil {
		t.Fatal(err)
	}
	if err := emit(t.Context(), "no spaces", occurredAt, nil); err == nil {
		t.Error("an invalid event id must be refused")
	}
	mqtt.publishFailed = errors.New("not connected")
	if err := emit(t.Context(), "reading-2", occurredAt, nil); err == nil {
		t.Error("an event that was not sent must be reported to the adapter, which keeps it")
	}

	published := mqtt.publishes()
	want := recordedPublish{topic: "demo/dev/site/" + testkit.SiteID + "/printer/event", payload: `{"eventId":"reading-1","occurredAt":"2026-12-30T18:00:00.000Z","payload":{"celsius":-18.5}}`}
	if len(published) != 1 || published[0] != want {
		t.Fatalf("unexpected publishes: %+v", published)
	}
}

func TestChannelSubscriptionFollowsTheAssignment(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent, _ := assignedAgent(t, mqtt, agentSystem{})
	applyJSON(t, boxAgent, assignedJSON(2, testkit.SiteID))
	applyJSON(t, boxAgent, assignedJSON(3, testkit.OtherSiteID))
	applyJSON(t, boxAgent, `{"schemaVersion":1,"configVersion":4}`)

	want := requestTopicOf(testkit.SiteID, "printer") + "," + requestTopicOf(testkit.OtherSiteID, "printer")
	if strings.Join(mqtt.subscribed, ",") != want || strings.Join(mqtt.unsubscribed, ",") != want {
		t.Fatalf("subscribed %v, unsubscribed %v", mqtt.subscribed, mqtt.unsubscribed)
	}
}

func refusedAgent(t *testing.T) (*agent, chan int) {
	exitCodes := make(chan int, 2)
	boxAgent, _ := assignedAgent(t, &fakeMQTT{}, agentSystem{shutdown: func(code int) { exitCodes <- code }})
	boxAgent.resetChannelSubscription()
	boxAgent.mqtt = &fakeMQTT{subscribeFailed: errors.New("refused")}
	boxAgent.channelRetryDelay = 20 * time.Millisecond
	return boxAgent, exitCodes
}

func TestARefusedSiteSubscriptionReconnectsOnce(t *testing.T) {
	boxAgent, exitCodes := refusedAgent(t)
	boxAgent.subscribeChannelOrReconnect(t.Context())
	boxAgent.subscribeChannelOrReconnect(t.Context())

	select {
	case <-exitCodes:
	case <-time.After(time.Second):
		t.Fatal("a refused site subscription never reconnected")
	}
	select {
	case <-exitCodes:
		t.Fatal("two refusals inside one delay must reconnect once")
	case <-time.After(60 * time.Millisecond):
	}
}

func TestTheReconnectIsCancelledWhenTheBoxIsUnassignedMeanwhile(t *testing.T) {
	boxAgent, exitCodes := refusedAgent(t)
	boxAgent.subscribeChannelOrReconnect(t.Context())
	boxAgent.config.Store(site.Unassigned())
	select {
	case <-exitCodes:
		t.Fatal("an unassigned box has no channel to reconnect for")
	case <-time.After(80 * time.Millisecond):
	}
}

func TestAnotherSiteNeverInheritsStoredData(t *testing.T) {
	boxAgent, device := assignedAgent(t, &fakeMQTT{}, agentSystem{})
	boxAgent.env.ConfigDir = t.TempDir()
	applyJSON(t, boxAgent, assignedJSON(2, testkit.OtherSiteID))
	stored := device.access.DataDir
	if err := os.MkdirAll(stored, 0o700); err != nil {
		t.Fatal(err)
	}
	applyJSON(t, boxAgent, assignedJSON(3, testkit.OtherSiteID))
	if _, err := os.Stat(stored); err != nil {
		t.Fatal("the same site must keep its data")
	}
	applyJSON(t, boxAgent, assignedJSON(4, testkit.SiteID))
	if _, err := os.Stat(stored); !os.IsNotExist(err) || device.access.DataDir == stored {
		t.Fatalf("the previous site's data is still there: %v", err)
	}
}
