package agent

import (
	"context"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/site"
)

// resetChannelSubscription forgets the site subscriptions after a reconnect: the session starts
// clean, so the broker no longer holds them.
func (boxAgent *agent) resetChannelSubscription() {
	boxAgent.subscriptionMu.Lock()
	defer boxAgent.subscriptionMu.Unlock()
	clear(boxAgent.subscribedTopics)
}

// wantedRequestTopics is one request topic per configured adapter of the current site, and none
// while unassigned (docs/contract.md §2).
func (boxAgent *agent) wantedRequestTopics(config *site.Config) map[string]bool {
	topics := map[string]bool{}
	for _, active := range config.Services {
		topics[boxAgent.requestTopic(config, active)] = true
	}
	return topics
}

func (boxAgent *agent) requestTopic(config *site.Config, active site.ActiveService) string {
	return boxAgent.env.Profile.AdapterTopic(boxAgent.env.Stage, config.SiteID, active.Adapter.Name, "request")
}

// reconcileChannelSubscription subscribes to the current site's request topics and nothing else:
// unsubscribing what is no longer wanted first, and subscribing to none while unassigned.
func (boxAgent *agent) reconcileChannelSubscription(ctx context.Context) error {
	boxAgent.subscriptionMu.Lock()
	defer boxAgent.subscriptionMu.Unlock()

	wanted := boxAgent.wantedRequestTopics(boxAgent.config.Load())
	for topic := range boxAgent.subscribedTopics {
		if wanted[topic] {
			continue
		}
		if err := boxAgent.mqtt.Unsubscribe(ctx, topic); err != nil {
			return err
		}
		boxAgent.logger.Info("box.channel_unsubscribed", "topic", topic)
		delete(boxAgent.subscribedTopics, topic)
	}
	for topic := range wanted {
		if boxAgent.subscribedTopics[topic] {
			continue
		}
		if err := boxAgent.mqtt.Subscribe(ctx, topic); err != nil {
			return err
		}
		boxAgent.logger.Info("box.channel_subscribed", "topic", topic)
		boxAgent.subscribedTopics[topic] = true
	}
	return nil
}

// channelRetryDelay is how long a refused site subscription waits before the agent reconnects. It also
// bounds the reconnects to one a minute if the refusal persists.
const channelRetryDelay = time.Minute

// subscribeChannelOrReconnect subscribes to the current site and, if the broker refuses, restarts the
// process (procd respawns it) once the delay passes with the channel still missing. IoT Core reads the
// thing attribute the policy matches on only when a connection opens (bench, 2026-10-01), so a box
// assigned or reassigned while connected is refused its new site until it reconnects.
func (boxAgent *agent) subscribeChannelOrReconnect(ctx context.Context) {
	err := boxAgent.reconcileChannelSubscription(ctx)
	if err == nil {
		return
	}
	boxAgent.logger.Error("box.subscribe_failed", "message", err.Error())
	if !boxAgent.isChannelRetryArmed.CompareAndSwap(false, true) {
		return
	}
	time.AfterFunc(boxAgent.channelRetryDelay, func() {
		boxAgent.isChannelRetryArmed.Store(false)
		if ctx.Err() != nil || !boxAgent.isMissingChannel() {
			return
		}
		boxAgent.logger.Warn("box.channel_reconnect", "reason", "site subscription refused")
		boxAgent.shutdown(0)
	})
}

// isMissingChannel: a configured adapter of the current site has no subscription.
func (boxAgent *agent) isMissingChannel() bool {
	boxAgent.subscriptionMu.Lock()
	defer boxAgent.subscriptionMu.Unlock()
	for topic := range boxAgent.wantedRequestTopics(boxAgent.config.Load()) {
		if !boxAgent.subscribedTopics[topic] {
			return true
		}
	}
	return false
}
