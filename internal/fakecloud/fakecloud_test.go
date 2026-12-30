package fakecloud

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MauricioLeon54/aldaba/contract"
)

func TestEveryExampleFollowsItsSchema(t *testing.T) {
	schemas := CompileSchemas(t)
	for name, schema := range schemas {
		example, err := contract.Files.ReadFile("examples/" + name + ".json")
		if err != nil {
			t.Errorf("%s has no example", name)
			continue
		}
		if err := Validate(schema, example); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The bodies inside the general messages have a schema of their own.
	for file, schema := range map[string]string{"request": "print-job", "event": "print-result"} {
		raw, _ := contract.Files.ReadFile("examples/" + file + ".json")
		var message struct{ Body, Payload json.RawMessage }
		_ = json.Unmarshal(raw, &message)
		if err := Validate(schemas[schema], append(message.Body, message.Payload...)); err != nil {
			t.Errorf("%s inside %s: %v", schema, file, err)
		}
	}
	for name, wrong := range map[string]string{
		"request":            `{"requestId":"r","operation":"print","host":"10.0.0.9"}`,
		"print-job":          `{"jobId":"j","printerId":"p","ttlSec":60,"data":"eA==","url":"https://x"}`,
		"credentials-answer": `{"requestId":"7d0f6c1e-3b2a-4c5d-8e9f-0a1b2c3d4e5f","credentials":{}}`,
		"configuration":      `{"schemaVersion":1,"configVersion":1,"lan":{"mode":"static"}}`,
	} {
		if Validate(schemas[name], []byte(wrong)) == nil {
			t.Errorf("%s accepts %s", name, wrong)
		}
	}
}

// AWS refuses a policy over 2,048 characters, without counting spaces.
func TestPoliciesFitEvenWithTheLongestNames(t *testing.T) {
	for _, resource := range []string{"DevicePolicy", "ClaimPolicy"} {
		rendered, err := RenderPolicy(resource, strings.Repeat("p", 16), strings.Repeat("s", 16))
		if err != nil {
			t.Fatal(err)
		}
		// Regions such as ap-southeast-2 are five characters longer than us-east-2.
		size := len(rendered.Text) + 5*strings.Count(rendered.Text, "us-east-2")
		t.Logf("%s: %d characters", resource, size)
		if size > 2048 {
			t.Errorf("%s has %d characters", resource, size)
		}
	}
}

func TestABoxReachesOnlyItsOwnSiteAndThings(t *testing.T) {
	device, err := RenderPolicy("DevicePolicy", ProductID, Stage)
	if err != nil {
		t.Fatal(err)
	}
	claim, _ := RenderPolicy("ClaimPolicy", ProductID, Stage)
	const other = "99999999-2222-3333-4444-555555555555"
	cases := []struct {
		policy   policy
		client   string
		site     string
		action   string
		resource string
		want     bool
	}{
		{device, Thing, SiteID, "iot:Publish", "topic/demo/dev/site/" + SiteID + "/printer/response", true},
		{device, Thing, SiteID, "iot:Subscribe", "topicfilter/demo/dev/site/" + SiteID + "/printer/request", true},
		{device, Thing, SiteID, "iot:Connect", "client/" + Thing, true},
		{device, Thing, SiteID, "iot:Connect", "client/demo-dev-box-000000000000", false},
		{device, Thing, SiteID, "iot:Publish", "topic/demo/dev/site/" + other + "/printer/response", false},
		{device, Thing, SiteID, "iot:Subscribe", "topicfilter/demo/dev/site/+/printer/request", false},
		{device, Thing, SiteID, "iot:Subscribe", "topicfilter/demo/dev/#", false},
		{device, Thing, SiteID, "iot:Subscribe", "topicfilter/#", false},
		{device, Thing, SiteID, "iot:Publish", "topic/demo/dev/site/" + SiteID + "/printer/request", false},
		{device, Thing, SiteID, "iot:Publish", "topic/demo/prod/site/" + SiteID + "/printer/response", false},
		{device, Thing, SiteID, "iot:Subscribe", "topicfilter/demo/dev/box/demo-dev-box-000000000000/credentials", false},
		{device, Thing, SiteID, "iot:Publish", "topic/demo/dev/box/" + Thing + "/credentials", false},
		{device, Thing, SiteID, "iot:Publish", "topic/$aws/things/demo-dev-box-000000000000/shadow/name/config/update", false},
		{device, Thing, "", "iot:Subscribe", "topicfilter/demo/dev/site/" + SiteID + "/printer/request", false},
		{device, Thing, "", "iot:Publish", "topic/demo/dev/box/" + Thing + "/telemetry", true},
		{claim, "claim-" + Serial, "", "iot:Publish", "topic/$aws/certificates/create/json", true},
		{claim, "claim-" + Serial, "", "iot:Publish", "topic/$aws/provisioning-templates/other-dev-box/provision/json", false},
		{claim, "claim-" + Serial, SiteID, "iot:Publish", "topic/demo/dev/box/" + Thing + "/telemetry", false},
	}
	for _, testCase := range cases {
		if got := testCase.policy.allows(testCase.action, testCase.resource, testCase.client, testCase.site); got != testCase.want {
			t.Errorf("%s on %s (site %q): got %v", testCase.action, testCase.resource, testCase.site, got)
		}
	}
}
