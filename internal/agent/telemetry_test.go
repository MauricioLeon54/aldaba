package agent

import (
	"strings"
	"testing"
)

func TestTelemetryNeverCarriesResultsCredentialsOrTokens(t *testing.T) {
	mqtt := &fakeMQTT{}
	boxAgent := agentHoldingSecrets(t, mqtt)

	boxAgent.publishTelemetry(t.Context())

	var sample string
	for _, published := range mqtt.publishes() {
		if published.topic == boxAgent.env.BoxTopic("telemetry") {
			sample = published.payload
		}
	}
	if !strings.Contains(sample, `"reachable":true`) || !strings.Contains(sample, `"delivered":1`) {
		t.Fatalf("the sample must reflect the check and the request, or this test proves nothing: %s", sample)
	}
	assertCarriesNoSecret(t, "telemetry", sample)
}
