// Package broker keeps the one outbound MQTT connection.
package broker

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"sync/atomic"
	"time"

	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"
)

// MaxMessageBytes is AWS IoT Core's MQTT payload limit. A larger publish closes the connection, so it
// is refused before sending.
const MaxMessageBytes = 128 << 10

const mqttOperationTimeout = 10 * time.Second

// publisher is the only thing most of the agent needs from MQTT, so it can be faked in tests.
// publishJSON returns once the broker acknowledged the QoS 1 publish.
type Publisher interface {
	PublishJSON(ctx context.Context, topic string, payload any) error
}

// Session is a thin wrapper over autopaho: one TLS identity, outbound only, reconnecting with
// exponential backoff. It knows nothing about adapters, shadows or jobs.
type Session struct {
	manager atomic.Pointer[autopaho.ConnectionManager]
	// connection ends when the open connection drops. Nil before the first one.
	connection atomic.Pointer[context.Context]
}

type Options struct {
	ServerURL        *url.URL
	TlsConfig        *tls.Config
	ClientID         string
	OnConnectionUp   func()
	OnConnectionDown func()
	OnMessage        func(topic string, payload []byte)
	Logger           *slog.Logger
}

// start returns immediately; autopaho connects in the background until ctx ends. The callbacks can
// fire before start returns, so everything they touch must exist before it is called.
// No Last Will and nothing retained: IoT presence events tell the server when a box goes dark.
func (session *Session) Start(ctx context.Context, options Options) error {
	var endConnection atomic.Pointer[context.CancelFunc]
	manager, err := autopaho.NewConnection(ctx, autopaho.ClientConfig{
		ServerUrls:                    []*url.URL{options.ServerURL},
		TlsCfg:                        options.TlsConfig,
		KeepAlive:                     30,
		CleanStartOnInitialConnection: true,
		ReconnectBackoff:              autopaho.NewExponentialBackoff(time.Second, time.Minute, 2*time.Second, 2),
		OnConnectionUp: func(manager *autopaho.ConnectionManager, _ *paho.Connack) {
			// Can fire before NewConnection has returned.
			session.manager.Store(manager)
			connection, end := context.WithCancel(ctx)
			session.connection.Store(&connection)
			endConnection.Store(&end)
			options.Logger.Info("box.mqtt_connected", "clientId", options.ClientID)
			// autopaho requires this callback not to block; the handler subscribes and publishes.
			go options.OnConnectionUp()
		},
		OnConnectionDown: func() bool {
			options.Logger.Warn("box.mqtt_disconnected")
			if end := endConnection.Load(); end != nil {
				(*end)()
			}
			options.OnConnectionDown()
			return true
		},
		OnConnectError: func(err error) { options.Logger.Error("box.mqtt_error", "message", err.Error()) },
		ClientConfig: paho.ClientConfig{
			ClientID: options.ClientID,
			OnPublishReceived: []func(paho.PublishReceived) (bool, error){func(received paho.PublishReceived) (bool, error) {
				// paho calls this on its receive loop; a slow device must not stall the MQTT session.
				go options.OnMessage(received.Packet.Topic, received.Packet.Payload)
				return true, nil
			}},
		},
	})
	if err != nil {
		return err
	}
	session.manager.Store(manager)
	return nil
}

// limit bounds one operation. A broker never answers on the next connection what it was asked on the last
// one, so losing the connection ends the wait instead of holding the box until the timeout.
func (session *Session) limit(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, mqttOperationTimeout)
	connection := session.connection.Load()
	if connection == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(*connection, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func (session *Session) connectionManager() (*autopaho.ConnectionManager, error) {
	manager := session.manager.Load()
	if manager == nil {
		return nil, errors.New("mqtt session not started")
	}
	return manager, nil
}

func (session *Session) PublishJSON(ctx context.Context, topic string, payload any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode payload for %s: %w", topic, err)
	}
	if len(encoded) > MaxMessageBytes {
		return fmt.Errorf("message for %s is %d bytes, over the broker's limit", topic, len(encoded))
	}
	manager, err := session.connectionManager()
	if err != nil {
		return err
	}
	ctx, cancel := session.limit(ctx)
	defer cancel()
	_, err = manager.Publish(ctx, &paho.Publish{Topic: topic, QoS: 1, Payload: encoded})
	return err
}

// maxTopicsPerSubscribe is an AWS IoT Core limit: it refuses the whole request over it.
const maxTopicsPerSubscribe = 8

func (session *Session) Subscribe(ctx context.Context, topics ...string) error {
	manager, err := session.connectionManager()
	if err != nil {
		return err
	}
	for group := range slices.Chunk(topics, maxTopicsPerSubscribe) {
		subscriptions := make([]paho.SubscribeOptions, 0, len(group))
		for _, topic := range group {
			subscriptions = append(subscriptions, paho.SubscribeOptions{Topic: topic, QoS: 1})
		}
		if err := session.subscribeGroup(ctx, manager, subscriptions); err != nil {
			return err
		}
	}
	return nil
}

func (session *Session) subscribeGroup(ctx context.Context, manager *autopaho.ConnectionManager, subscriptions []paho.SubscribeOptions) error {
	ctx, cancel := session.limit(ctx)
	defer cancel()
	_, err := manager.Subscribe(ctx, &paho.Subscribe{Subscriptions: subscriptions})
	return err
}

func (session *Session) Unsubscribe(ctx context.Context, topics ...string) error {
	manager, err := session.connectionManager()
	if err != nil {
		return err
	}
	ctx, cancel := session.limit(ctx)
	defer cancel()
	_, err = manager.Unsubscribe(ctx, &paho.Unsubscribe{Topics: topics})
	return err
}

func (session *Session) Done() <-chan struct{} {
	manager, err := session.connectionManager()
	if err != nil {
		closed := make(chan struct{})
		close(closed)
		return closed
	}
	return manager.Done()
}

func (session *Session) AwaitConnection(ctx context.Context) error {
	manager, err := session.connectionManager()
	if err != nil {
		return err
	}
	return manager.AwaitConnection(ctx)
}

// disconnect ends the session cleanly, bounded so a dead link cannot hang shutdown.
func (session *Session) Disconnect() {
	manager, err := session.connectionManager()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), mqttOperationTimeout)
	defer cancel()
	_ = manager.Disconnect(ctx)
}
