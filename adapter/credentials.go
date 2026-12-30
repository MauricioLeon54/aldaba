package adapter

import (
	"encoding/json"
	"log/slog"
)

// Credentials are one adapter's user name and password. They exist only in this process's memory:
// never in a file, a log, telemetry, the shadow or an error. Every way of printing them prints a
// placeholder, so a careless log line cannot leak them either.
type Credentials struct {
	Username string
	Password string
}

const redactedCredentials = "[redacted]"

func (Credentials) String() string { return redactedCredentials }

func (Credentials) GoString() string { return redactedCredentials }

func (Credentials) LogValue() slog.Value { return slog.StringValue(redactedCredentials) }

func (Credentials) MarshalJSON() ([]byte, error) { return json.Marshal(redactedCredentials) }
