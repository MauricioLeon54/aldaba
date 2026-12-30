// Package request runs one operation of an adapter and reports how it ended.
package request

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/site"
	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

const (
	defaultRequestTimeout = 15 * time.Second
	maxRequestTimeout     = 60 * time.Second
	MaxErrorMessageBytes  = 256
)

// message is docs/contract.md §3.1.
type message struct {
	RequestID string          `json:"requestId"`
	Operation string          `json:"operation"`
	Body      json.RawMessage `json:"body"`
	TimeoutMs *int            `json:"timeoutMs"`
}

func Parse(payload []byte) (message, error) {
	var message message
	if err := json.Unmarshal(payload, &message); err != nil {
		return message, errors.New("not a valid JSON request")
	}
	if message.RequestID == "" || len(message.RequestID) > 64 || message.Operation == "" {
		return message, errors.New("requestId (at most 64 bytes) and operation are required")
	}
	return message, nil
}

func resolveTimeout(requestedMs *int) time.Duration {
	if requestedMs == nil || *requestedMs <= 0 {
		return defaultRequestTimeout
	}
	// Compared in milliseconds: a huge value would overflow a Duration.
	return time.Duration(min(int64(*requestedMs), maxRequestTimeout.Milliseconds())) * time.Millisecond
}

// Run runs one request through its service, once, and reports what happened.
func Run(ctx context.Context, active site.ActiveService, message message, logger *slog.Logger) response {
	logger = logger.With("adapter", active.Adapter.Name, "requestId", message.RequestID)
	response := response{RequestID: message.RequestID}
	if !slices.Contains(active.Adapter.Operations, message.Operation) {
		logger.Warn("box.request_rejected", "message", "operation is not on the list")
		response.Outcome, response.Message = OutcomeRejected, "unsupported operation"
		return response
	}
	logger = logger.With("operation", message.Operation)

	ctx, cancel := context.WithTimeout(ctx, resolveTimeout(message.TimeoutMs))
	defer cancel()
	startedAt := time.Now()
	result, err := active.Service.Handle(ctx, adapter.Request{ID: message.RequestID, Operation: message.Operation, Body: message.Body})
	response.DurationMs = time.Since(startedAt).Milliseconds()
	if err == nil {
		response.Result, err = encodeResult(result)
	}
	var timeout interface{ Timeout() bool }
	switch {
	case err == nil:
		response.Outcome = OutcomeDelivered
		logger.Info("box.request_delivered", "durationMs", response.DurationMs)
	case errors.Is(err, adapter.ErrRejected):
		response.Outcome = OutcomeRejected
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()):
		response.Outcome = outcomeTimeout
	default:
		response.Outcome = outcomeError
	}
	if err != nil {
		response.Message = textlimit.Truncate(err.Error(), MaxErrorMessageBytes)
		logger.Warn("box.request_failed", "outcome", response.Outcome, "message", response.Message, "durationMs", response.DurationMs)
	}
	return response
}
