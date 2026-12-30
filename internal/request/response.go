package request

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/MauricioLeon54/aldaba/internal/broker"
)

const (
	OutcomeDelivered = "DELIVERED"
	OutcomeRejected  = "REJECTED_OPERATION"
	outcomeTimeout   = "CHANNEL_TIMEOUT"
	outcomeError     = "CHANNEL_ERROR"
)

// response is docs/contract.md §3.2. Outcomes are facts, not interpretations: what a timeout
// means for the business is the server's decision.
type response struct {
	RequestID  string          `json:"requestId"`
	Outcome    string          `json:"outcome"`
	Result     json.RawMessage `json:"result,omitempty"`
	Message    string          `json:"message,omitempty"`
	DurationMs int64           `json:"durationMs"`
}

// encodeResult leaves room for the rest of the response inside the broker's limit.
func encodeResult(result any) (json.RawMessage, error) {
	if result == nil {
		return nil, nil
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, errors.New("the operation finished but its result could not be encoded")
	}
	if len(encoded) > broker.MaxMessageBytes-1024 {
		return nil, fmt.Errorf("the operation finished but its result is too large to send (%d bytes)", len(encoded))
	}
	return encoded, nil
}
