package registration

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/MauricioLeon54/aldaba/internal/broker"
	"github.com/MauricioLeon54/aldaba/internal/environment"
	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

func once(ctx context.Context, env environment.Settings, logger *slog.Logger) error {
	tlsConfig, err := broker.LoadTLSConfig(env.CaPath(), env.ClaimCertPath(), env.ClaimKeyPath())
	if err != nil {
		return fmt.Errorf("claim certificate: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, provisioningAttemptTimeout)
	defer cancel()

	responder := &mqttRequestResponder{waiting: map[string]chan inboundMessage{}}
	responder.session = &broker.Session{}
	clientID := "claim-" + env.Serial
	if err := responder.session.Start(ctx, broker.Options{
		ServerURL:        env.MqttURL,
		TlsConfig:        tlsConfig,
		ClientID:         clientID,
		Logger:           logger,
		OnConnectionUp:   func() {},
		OnConnectionDown: func() {},
		OnMessage:        responder.deliver,
	}); err != nil {
		return err
	}
	defer responder.session.Disconnect()

	if err := responder.session.AwaitConnection(ctx); err != nil {
		return fmt.Errorf("connect as %s: %w", clientID, err)
	}
	topics := buildTopics(env.Profile.ProvisioningTemplate(env.Stage))
	if err := responder.session.Subscribe(ctx, topics.Subscriptions()...); err != nil {
		return err
	}
	credentials, err := provisionByClaim(ctx, responder, topics, env.Serial)
	if err != nil {
		return err
	}
	if credentials.thingName != env.ThingName() {
		// The certificate is active and its key exists only here, so keep it; the IoT policy will
		// refuse the mismatched client id and the log says why.
		logger.Error("box.provisioned_thing_mismatch", "expected", env.ThingName(), "actual", credentials.thingName)
	}
	if err := storeDeviceCredentials(env, credentials); err != nil {
		return err
	}
	logger.Info("box.provisioned", "thingName", credentials.thingName, "certificateId", credentials.certificateID)
	return nil
}

type inboundMessage struct {
	topic   string
	payload []byte
}

// mqttRequestResponder turns the provisioning API's accepted/rejected topics into calls.
type mqttRequestResponder struct {
	session *broker.Session
	mu      sync.Mutex
	waiting map[string]chan inboundMessage
}

func (responder *mqttRequestResponder) deliver(topic string, payload []byte) {
	responder.mu.Lock()
	defer responder.mu.Unlock()
	if answer, ok := responder.waiting[topic]; ok {
		select {
		case answer <- inboundMessage{topic: topic, payload: payload}:
		default:
		}
	}
}

func (responder *mqttRequestResponder) request(ctx context.Context, topic string, payload any, acceptedTopic string, rejectedTopic string) ([]byte, error) {
	answer := make(chan inboundMessage, 1)
	responder.mu.Lock()
	responder.waiting[acceptedTopic] = answer
	responder.waiting[rejectedTopic] = answer
	responder.mu.Unlock()
	defer func() {
		responder.mu.Lock()
		delete(responder.waiting, acceptedTopic)
		delete(responder.waiting, rejectedTopic)
		responder.mu.Unlock()
	}()

	if err := responder.session.PublishJSON(ctx, topic, payload); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("no answer on %s: %w", acceptedTopic, ctx.Err())
	case message := <-answer:
		if message.topic == rejectedTopic {
			return nil, fmt.Errorf("%w: %s", errRefused, textlimit.Truncate(string(message.payload), 512))
		}
		return message.payload, nil
	}
}
