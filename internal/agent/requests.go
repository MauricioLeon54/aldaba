package agent

import (
	"context"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/request"
	"github.com/MauricioLeon54/aldaba/internal/site"
)

// handleRequest runs one request. It is answered only if it arrived on the request topic of an adapter
// configured for the site this box is assigned to *now*: a message still in flight from a previous
// assignment must never reach the new site's devices, and the topic alone picks the adapter, so one
// adapter's topic can never carry another's operation.
func (boxAgent *agent) handleRequest(ctx context.Context, topic string, payload []byte) {
	config := boxAgent.config.Load()
	active := boxAgent.serviceForTopic(config, topic)
	if active == nil {
		boxAgent.logger.Warn("box.request_dropped", "topic", topic, "message", "not a request topic of the current site")
		return
	}
	message, err := request.Parse(payload)
	if err != nil {
		boxAgent.logger.Warn("box.request_malformed", "adapter", active.Adapter.Name, "message", err.Error())
		return
	}
	if !boxAgent.recent.IsNew(message.RequestID) {
		boxAgent.logger.Warn("box.request_repeated", "adapter", active.Adapter.Name, "requestId", message.RequestID)
		return
	}

	response := request.Run(ctx, *active, message, boxAgent.logger)
	boxAgent.counters.Record(response.Outcome, time.Now())

	responseTopic := boxAgent.env.Profile.AdapterTopic(boxAgent.env.Stage, config.SiteID, active.Adapter.Name, "response")
	if err := boxAgent.mqtt.PublishJSON(ctx, responseTopic, response); err != nil {
		boxAgent.logger.Error("box.response_publish_failed", "requestId", message.RequestID, "message", err.Error())
	}
}

func (boxAgent *agent) serviceForTopic(config *site.Config, topic string) *site.ActiveService {
	for index := range config.Services {
		if topic == boxAgent.requestTopic(config, config.Services[index]) {
			return &config.Services[index]
		}
	}
	return nil
}
