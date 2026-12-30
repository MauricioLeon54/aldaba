package agent

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/request"
	"github.com/MauricioLeon54/aldaba/internal/timestamp"
)

var errInvalidEventID = errors.New("an event id must be 1 to 64 letters, digits, dashes or underscores")

var eventIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (boxAgent *agent) emitTo(topic string) adapter.Emit {
	return func(ctx context.Context, eventID string, occurredAt time.Time, payload any) error {
		if !eventIDPattern.MatchString(eventID) {
			return errInvalidEventID
		}
		return boxAgent.mqtt.PublishJSON(ctx, topic, request.Event{EventID: eventID, OccurredAt: timestamp.Format(occurredAt), Payload: payload})
	}
}
