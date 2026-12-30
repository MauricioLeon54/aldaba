package agent

import (
	"fmt"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/environment"
	"github.com/MauricioLeon54/aldaba/internal/release"
	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

const (
	credentialsAnswerTopic = "demo/dev/box/" + testkit.Thing + "/credentials"
	credentialsGetTopic    = "demo/dev/box/" + testkit.Thing + "/credentials/get"
)

func credentialsRequests(t *testing.T, mqtt *fakeMQTT) []string {
	t.Helper()
	var requestIDs []string
	for _, published := range mqtt.publishes() {
		if published.topic != credentialsGetTopic {
			continue
		}
		decoded := decodeJSON(t, published.payload)
		requestID, _ := decoded["requestId"].(string)
		if len(decoded) != 1 || !environment.UuidPattern.MatchString(requestID) {
			t.Fatalf("a credentials request is exactly {requestId: uuid}: %s", published.payload)
		}
		requestIDs = append(requestIDs, requestID)
	}
	return requestIDs
}

func latestCredentialsRequest(t *testing.T, mqtt *fakeMQTT) string {
	t.Helper()
	requestIDs := credentialsRequests(t, mqtt)
	if len(requestIDs) == 0 {
		t.Fatal("no credentials request was published")
	}
	return requestIDs[len(requestIDs)-1]
}

func credentialsAnswerFor(requestID string, version int64, username string, password string) []byte {
	return fmt.Appendf(nil, `{"requestId":%q,"credentialsVersion":%d,"credentials":{"printer":{"username":%q,"password":%q}}}`, requestID, version, username, password)
}

func credentialsJSON(configVersion int, site string, credentialsVersion int) string {
	return fmt.Sprintf(`{"schemaVersion":1,"configVersion":%d,"siteId":%q,"credentialsVersion":%d,"adapters":{"printer":{"host":"192.168.1.100"}}}`, configVersion, site, credentialsVersion)
}

func TestASiteWithoutCredentialsNeverAsks(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent, _ := assignedAgent(t, mqtt, agentSystem{})
	boxAgent.updates = &release.Guard{}
	boxAgent.onConnected(t.Context())
	if requests := credentialsRequests(t, mqtt); len(requests) != 0 {
		t.Fatalf("asked %d times", len(requests))
	}
}

func TestOnlyTheAnswerToTheLatestRequestIsAccepted(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent, device := assignedAgent(t, mqtt, agentSystem{})
	ctx := t.Context()
	boxAgent.handleMessage(ctx, credentialsAnswerTopic, credentialsAnswerFor("unasked", 1, "x", "x"))
	applyJSON(t, boxAgent, credentialsJSON(2, testkit.SiteID, 2))
	superseded := latestCredentialsRequest(t, mqtt)
	boxAgent.credentials.Resume(ctx)
	latest := latestCredentialsRequest(t, mqtt)

	boxAgent.handleMessage(ctx, credentialsAnswerTopic, credentialsAnswerFor(superseded, 2, "old", "old"))
	if device.access.Credentials() != nil {
		t.Fatal("an answer nobody is waiting for must be ignored")
	}
	boxAgent.handleMessage(ctx, credentialsAnswerTopic, credentialsAnswerFor(latest, 2, "operator", "pw-9f3c1e"))
	boxAgent.handleMessage(ctx, credentialsAnswerTopic, credentialsAnswerFor(latest, 2, "other", "other"))
	if held := device.access.Credentials(); held == nil || held.Username != "operator" {
		t.Fatal("the first answer to the latest request is the one that counts")
	}
	if boxAgent.credentials.ForAdapter("gate") != nil {
		t.Fatal("an adapter must only see its own credentials")
	}
	before := len(credentialsRequests(t, mqtt))
	boxAgent.credentials.Resume(ctx)
	if len(credentialsRequests(t, mqtt)) != before {
		t.Fatal("a reconnection with the right version must not ask again")
	}
}

func TestAnUnansweredRequestIsRetriedUntilTheRightVersionArrives(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent, device := assignedAgent(t, mqtt, agentSystem{})
	boxAgent.credentials.RetryDelay = 10 * time.Millisecond
	awaitRequests := func(count int) {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Second); len(credentialsRequests(t, mqtt)) < count; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("expected %d requests, got %d", count, len(credentialsRequests(t, mqtt)))
			}
		}
	}

	applyJSON(t, boxAgent, credentialsJSON(2, testkit.SiteID, 3))
	awaitRequests(3)
	// Answer until one lands before the next retry replaces its request.
	answerWith := func(version int64) {
		for boxAgent.credentials.Held.Load() == nil || boxAgent.credentials.Held.Load().Version != version {
			boxAgent.handleMessage(t.Context(), credentialsAnswerTopic, credentialsAnswerFor(latestCredentialsRequest(t, mqtt), version, "operator", "pw"))
		}
	}
	answerWith(2)
	if device.access.Credentials() == nil {
		t.Fatal("an older version is better than none")
	}
	awaitRequests(len(credentialsRequests(t, mqtt)) + 1)
	answerWith(3)
	settled := len(credentialsRequests(t, mqtt))
	time.Sleep(100 * time.Millisecond)
	if len(credentialsRequests(t, mqtt)) != settled {
		t.Fatal("the right version must end the retries")
	}
}

func TestCredentialsFollowTheSite(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent, device := assignedAgent(t, mqtt, agentSystem{})
	ctx := t.Context()
	receive := func(version int64) {
		boxAgent.handleMessage(ctx, credentialsAnswerTopic, credentialsAnswerFor(latestCredentialsRequest(t, mqtt), version, "operator", "pw"))
	}

	applyJSON(t, boxAgent, credentialsJSON(2, testkit.SiteID, 1))
	receive(1)
	applyJSON(t, boxAgent, credentialsJSON(3, testkit.SiteID, 1))
	if count := len(credentialsRequests(t, mqtt)); count != 1 {
		t.Fatalf("an unchanged version must not ask again: %d", count)
	}
	applyJSON(t, boxAgent, credentialsJSON(4, testkit.SiteID, 2))
	if device.access.Credentials() == nil || len(credentialsRequests(t, mqtt)) != 2 || device.configured.Load() != 1 {
		t.Fatal("a rotation asks again, keeps the old ones meanwhile and restarts nothing")
	}
	receive(2)

	applyJSON(t, boxAgent, credentialsJSON(5, testkit.OtherSiteID, 2))
	if device.access.Credentials() != nil || len(credentialsRequests(t, mqtt)) != 3 {
		t.Fatal("another site must never use the previous site's credentials, even at the same version")
	}
	receive(2)
	applyJSON(t, boxAgent, `{"schemaVersion":1,"configVersion":6}`)
	if device.access.Credentials() != nil {
		t.Fatal("an unassigned box holds no credentials")
	}
}

func TestNullClearsTheCredentials(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent, device := assignedAgent(t, mqtt, agentSystem{})
	applyJSON(t, boxAgent, credentialsJSON(2, testkit.SiteID, 1))
	boxAgent.handleMessage(t.Context(), credentialsAnswerTopic, credentialsAnswerFor(latestCredentialsRequest(t, mqtt), 1, "operator", "pw"))
	applyJSON(t, boxAgent, credentialsJSON(3, testkit.SiteID, 2))
	boxAgent.handleMessage(t.Context(), credentialsAnswerTopic, []byte(`{"requestId":"`+latestCredentialsRequest(t, mqtt)+`","credentials":null}`))
	if device.access.Credentials() != nil {
		t.Fatal("null must clear them")
	}
}
