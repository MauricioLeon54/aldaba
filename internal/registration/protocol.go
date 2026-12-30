package registration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// topics are the AWS IoT fleet-provisioning MQTT API topics of docs/contract.md §9.
type topics struct {
	create           string
	createAccepted   string
	createRejected   string
	register         string
	registerAccepted string
	registerRejected string
}

func buildTopics(templateName string) topics {
	register := fmt.Sprintf("$aws/provisioning-templates/%s/provision/json", templateName)
	return topics{
		create:           "$aws/certificates/create/json",
		createAccepted:   "$aws/certificates/create/json/accepted",
		createRejected:   "$aws/certificates/create/json/rejected",
		register:         register,
		registerAccepted: register + "/accepted",
		registerRejected: register + "/rejected",
	}
}

func (topics topics) Subscriptions() []string {
	return []string{topics.createAccepted, topics.createRejected, topics.registerAccepted, topics.registerRejected}
}

type createKeysAndCertificateResponse struct {
	CertificateID             string `json:"certificateId"`
	CertificatePem            string `json:"certificatePem"`
	PrivateKey                string `json:"privateKey"`
	CertificateOwnershipToken string `json:"certificateOwnershipToken"`
}

// registerThingRequest is AWS's RegisterThing payload: the template parameters travel under
// "parameters". docs/contract.md §9 names the one parameter, SerialNumber.
type registerThingRequest struct {
	CertificateOwnershipToken string            `json:"certificateOwnershipToken"`
	Parameters                map[string]string `json:"parameters"`
}

type registerThingResponse struct {
	ThingName string `json:"thingName"`
}

// deviceCredentials is the thing's own identity. The private key exists only here and on disk.
type deviceCredentials struct {
	certificateID  string
	certificatePem string
	privateKey     string
	thingName      string
}

// errRefused is a rejected/ answer from IoT Core or the pre-provisioning hook, as
// opposed to a network failure. Both are retried; the distinction is for the log.
var errRefused = errors.New("provisioning refused")

// requestResponder publishes one request and waits for its accepted or rejected answer.
type requestResponder interface {
	request(ctx context.Context, topic string, payload any, acceptedTopic string, rejectedTopic string) ([]byte, error)
}

// provisionByClaim runs CreateKeysAndCertificate then RegisterThing. Nothing is written here: the
// caller stores the credentials only once the thing exists and the certificate is active.
func provisionByClaim(ctx context.Context, responder requestResponder, topics topics, serial string) (deviceCredentials, error) {
	raw, err := responder.request(ctx, topics.create, struct{}{}, topics.createAccepted, topics.createRejected)
	if err != nil {
		return deviceCredentials{}, fmt.Errorf("CreateKeysAndCertificate: %w", err)
	}
	var created createKeysAndCertificateResponse
	if err := json.Unmarshal(raw, &created); err != nil {
		return deviceCredentials{}, fmt.Errorf("CreateKeysAndCertificate answer: %w", err)
	}
	if !strings.Contains(created.CertificatePem, "BEGIN CERTIFICATE") || !strings.Contains(created.PrivateKey, "PRIVATE KEY") || created.CertificateOwnershipToken == "" {
		return deviceCredentials{}, errors.New("CreateKeysAndCertificate answer is missing the certificate, key or ownership token")
	}

	raw, err = responder.request(ctx, topics.register, registerThingRequest{
		CertificateOwnershipToken: created.CertificateOwnershipToken,
		Parameters:                map[string]string{"SerialNumber": serial},
	}, topics.registerAccepted, topics.registerRejected)
	if err != nil {
		return deviceCredentials{}, fmt.Errorf("RegisterThing: %w", err)
	}
	var registered registerThingResponse
	if err := json.Unmarshal(raw, &registered); err != nil {
		return deviceCredentials{}, fmt.Errorf("RegisterThing answer: %w", err)
	}
	return deviceCredentials{certificateID: created.CertificateID, certificatePem: created.CertificatePem, privateKey: created.PrivateKey, thingName: registered.ThingName}, nil
}
