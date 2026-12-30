package fakecloud

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"
)

// This file is the broker's side: who may connect, what each client may use and what AWS answers.

func (fake *Cloud) ID() string { return "fakecloud" }

func (fake *Cloud) Provides(event byte) bool {
	return bytes.Contains([]byte{mochi.OnConnectAuthenticate, mochi.OnACLCheck, mochi.OnSubscribe, mochi.OnPublished}, []byte{event})
}

func (fake *Cloud) policyOf(clientID string) policy {
	if strings.HasPrefix(clientID, "claim-") {
		return fake.claimPolicy
	}
	return fake.devicePolicy
}

func (fake *Cloud) OnConnectAuthenticate(client *mochi.Client, _ packets.Packet) bool {
	fake.mu.Lock()
	fake.sites[client.ID] = fake.siteID
	fake.mu.Unlock()
	isAllowed := (client.ID == Thing || client.ID == "claim-"+Serial) && fake.policyOf(client.ID).allows("iot:Connect", "client/"+client.ID, client.ID, "")
	if !isAllowed {
		fake.report("%s may not connect", client.ID)
	}
	return isAllowed
}

func (fake *Cloud) OnACLCheck(client *mochi.Client, topic string, isWrite bool) bool {
	fake.mu.Lock()
	siteID := fake.sites[client.ID]
	fake.mu.Unlock()
	allowed := fake.policyOf(client.ID)
	isAllowed := isWrite && allowed.allows("iot:Publish", "topic/"+topic, client.ID, siteID) ||
		!isWrite && allowed.allows("iot:Subscribe", "topicfilter/"+topic, client.ID, siteID) && allowed.allows("iot:Receive", "topic/"+topic, client.ID, siteID)
	if !isAllowed {
		fake.report("%s has no permission for %s (publish %v)", client.ID, topic, isWrite)
	}
	return isAllowed
}

func (fake *Cloud) OnSubscribe(client *mochi.Client, packet packets.Packet) packets.Packet {
	if len(packet.Filters) > 8 {
		fake.report("%s asked for %d topics at once, AWS takes 8", client.ID, len(packet.Filters))
	}
	return packet
}

// schemaFor names the contract's schema for a topic the box publishes on; empty for AWS's own messages.
func schemaFor(topic string) string {
	switch {
	case strings.HasPrefix(topic, "$aws/"):
		return ""
	case strings.HasSuffix(topic, "/credentials/get"):
		return "credentials-request"
	default:
		return topic[strings.LastIndex(topic, "/")+1:]
	}
}

func (fake *Cloud) OnPublished(client *mochi.Client, packet packets.Packet) {
	if client.Net.Inline {
		return
	}
	topic := packet.TopicName
	if name := schemaFor(topic); name != "" {
		if fake.schemas[name] == nil {
			fake.report("%s has no schema", topic)
		} else if err := Validate(fake.schemas[name], packet.Payload); err != nil {
			fake.report("%s is off the contract: %v", topic, err)
		}
	}
	things := "$aws/things/" + Thing
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.received = append(fake.received, Message{Topic: topic, Payload: string(packet.Payload)})
	switch {
	case topic == "$aws/certificates/create/json":
		certificate, key := fake.issue("device")
		fake.issued++
		go fake.send(topic+"/accepted", map[string]string{"certificateId": "c1", "certificatePem": string(certificate), "privateKey": string(key), "certificateOwnershipToken": "t1"})
	case strings.HasPrefix(topic, "$aws/provisioning-templates/"):
		if !fake.registered || !strings.Contains(string(packet.Payload), `"SerialNumber":"`+Serial+`"`) {
			go fake.send(topic+"/rejected", map[string]string{"errorMessage": "not registered"})
			return
		}
		go fake.send(topic+"/accepted", map[string]string{"thingName": Thing})
	case topic == things+"/shadow/name/config/get":
		go fake.send(topic+"/accepted", json.RawMessage(`{"state":{"desired":`+fake.desired+`}}`))
	case topic == things+"/shadow/name/config/update":
		var update struct {
			State struct{ Reported json.RawMessage }
		}
		if json.Unmarshal(packet.Payload, &update) != nil || Validate(fake.schemas["reported"], update.State.Reported) != nil {
			fake.problems = append(fake.problems, "the reported configuration is off the contract: "+string(packet.Payload))
		}
	case topic == things+"/jobs/start-next":
		answer := map[string]any{}
		if fake.job != "" {
			answer["execution"] = map[string]any{"jobId": fake.job, "jobDocument": fake.jobDocument}
			fake.job = ""
		}
		go fake.send(topic+"/accepted", answer)
	case strings.HasPrefix(topic, things+"/jobs/") && strings.HasSuffix(topic, "/update"):
		if refusal := refuseDetails(packet.Payload); refusal != "" {
			fake.problems = append(fake.problems, "AWS would refuse this status, "+refusal+": "+string(packet.Payload))
			go fake.send(topic+"/rejected", map[string]string{"code": "InvalidRequest", "message": refusal})
		}
	case strings.HasSuffix(topic, "/credentials/get"):
		var request struct{ RequestID string }
		var configuration struct {
			CredentialsVersion int
			Adapters           map[string]json.RawMessage
		}
		_ = json.Unmarshal(packet.Payload, &request)
		_ = json.Unmarshal([]byte(fake.desired), &configuration)
		credentials := map[string]map[string]string{}
		for name := range configuration.Adapters {
			credentials[name] = map[string]string{"username": "operator", "password": Password}
		}
		go fake.send(strings.TrimSuffix(topic, "/get"), map[string]any{"requestId": request.RequestID, "credentialsVersion": configuration.CredentialsVersion, "credentials": credentials})
	}
}

var detailNamePattern = regexp.MustCompile(`^[a-zA-Z0-9:_-]{1,128}$`)

// refuseDetails is what the real service refused when asked on 2026-12-30.
func refuseDetails(payload []byte) string {
	var update struct {
		Status        string
		StatusDetails map[string]string `json:"statusDetails"`
	}
	if json.Unmarshal(payload, &update) != nil {
		return "it is not valid"
	}
	if update.Status == "REJECTED" {
		return "only a job that has not started can be rejected"
	}
	if len(update.StatusDetails) > 10 {
		return "more than ten details"
	}
	for name, value := range update.StatusDetails {
		if !detailNamePattern.MatchString(name) {
			return "detail name " + name
		}
		if value == "" || strings.ContainsFunc(value, func(character rune) bool { return unicode.Is(unicode.C, character) }) {
			return "value of " + name
		}
	}
	return ""
}
