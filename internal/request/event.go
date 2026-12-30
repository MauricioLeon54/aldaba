package request

// Event is docs/contract.md §3.3.
type Event struct {
	EventID    string `json:"eventId"`
	OccurredAt string `json:"occurredAt"`
	Payload    any    `json:"payload"`
}
