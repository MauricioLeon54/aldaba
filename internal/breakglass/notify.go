package breakglass

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/textlimit"
	"github.com/MauricioLeon54/aldaba/internal/tunnel"
)

func NotifyTopic(thingName string) string {
	return "$aws/things/" + thingName + "/tunnels/notify"
}

// accessToken is a tunnel access token: whoever holds it can join the tunnel. It is never written to
// a log, an error, a job update or telemetry; every way of printing it prints a placeholder.
type accessToken string

const redactedToken = "[redacted]"

func (accessToken) String() string { return redactedToken }

func (accessToken) GoString() string { return redactedToken }

func (accessToken) LogValue() slog.Value { return slog.StringValue(redactedToken) }

func (accessToken) MarshalJSON() ([]byte, error) { return json.Marshal(redactedToken) }

type tunnelNotify struct {
	token      accessToken
	region     string
	receivedAt time.Time
}

// parseTunnelNotify validates IoT Core's notify: destination mode, an SSH service, a region that
// can go into a hostname. No error quotes the token.
func parseTunnelNotify(payload []byte, now time.Time) (*tunnelNotify, error) {
	if len(payload) > maxNotifyBytes {
		return nil, fmt.Errorf("tunnel notify exceeds %d bytes", maxNotifyBytes)
	}
	var raw struct {
		ClientAccessToken string   `json:"clientAccessToken"`
		ClientMode        string   `json:"clientMode"`
		Region            string   `json:"region"`
		Services          []string `json:"services"`
	}
	if json.Unmarshal(payload, &raw) != nil {
		return nil, errors.New("tunnel notify is not a valid JSON object")
	}
	switch {
	case raw.ClientMode != string(tunnel.ModeDestination):
		return nil, fmt.Errorf("tunnel notify is for mode %q", textlimit.Truncate(raw.ClientMode, 32))
	case !tunnel.ValidRegion(raw.Region):
		return nil, errors.New("tunnel notify has no valid region")
	case !slices.Contains(raw.Services, breakGlassServiceID):
		return nil, fmt.Errorf("tunnel notify does not offer %s", breakGlassServiceID)
	case raw.ClientAccessToken == "":
		return nil, errors.New("tunnel notify has no access token")
	}
	return &tunnelNotify{token: accessToken(raw.ClientAccessToken), region: raw.Region, receivedAt: now}, nil
}
