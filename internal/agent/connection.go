package agent

import (
	"context"
	"strings"

	"github.com/MauricioLeon54/aldaba/internal/breakglass"
	"github.com/MauricioLeon54/aldaba/internal/broker"
)

// channelSubscriber is the part of the MQTT session the box needs to follow its site.
type channelSubscriber interface {
	broker.Publisher
	Subscribe(ctx context.Context, topics ...string) error
	Unsubscribe(ctx context.Context, topics ...string) error
}

// onConnected runs after every (re)connection. The session starts clean, so every subscription is
// made again; then the shadow is fetched, which is what assigns the box on a fresh start.
func (boxAgent *agent) onConnected(ctx context.Context) {
	boxAgent.isConnected.Store(true)
	boxAgent.refreshLED()
	boxAgent.reportPendingUpdate(ctx)
	topics := []string{boxAgent.env.BoxTopic("credentials")}
	if !boxAgent.env.IsBench() {
		topics = append(topics, boxAgent.shadow.Subscriptions()...)
		topics = append(topics, boxAgent.jobs.Subscriptions()...)
	}
	if err := boxAgent.mqtt.Subscribe(ctx, topics...); err != nil {
		boxAgent.logger.Error("box.subscribe_failed", "message", err.Error())
	}
	if !boxAgent.env.IsBench() {
		// Its own SUBSCRIBE, so a policy that does not grant it cannot cost shadow or jobs.
		if err := boxAgent.mqtt.Subscribe(ctx, breakglass.NotifyTopic(boxAgent.env.ThingName())); err != nil {
			boxAgent.logger.Error("box.subscribe_failed", "topic", "tunnels/notify", "message", err.Error())
		}
	}
	boxAgent.resetChannelSubscription()
	boxAgent.subscribeChannelOrReconnect(ctx)
	boxAgent.credentials.Resume(ctx)
	if !boxAgent.env.IsBench() {
		boxAgent.requestShadow(ctx)
		boxAgent.requestNextJob(ctx)
	}
	boxAgent.requestTelemetryNow()
}

func (boxAgent *agent) onDisconnected() {
	boxAgent.isConnected.Store(false)
	boxAgent.refreshLED()
}

// handleMessage routes one inbound publish. Anything that is not a credentials, tunnel, shadow or job
// topic can only be a request, and handleRequest accepts it only on a current site's topic.
func (boxAgent *agent) handleMessage(ctx context.Context, topic string, payload []byte) {
	switch {
	case topic == boxAgent.env.BoxTopic("credentials"):
		boxAgent.credentials.HandleAnswer(payload)
	case topic == breakglass.NotifyTopic(boxAgent.env.ThingName()):
		boxAgent.breakGlass.HandleNotify(payload)
	case strings.HasPrefix(topic, boxAgent.jobs.Prefix+"/"):
		boxAgent.handleJobMessage(ctx, topic, payload)
	case strings.HasPrefix(topic, "$aws/things/"):
		boxAgent.handleShadowMessage(ctx, topic, payload)
	default:
		boxAgent.handleRequest(ctx, topic, payload)
	}
}
