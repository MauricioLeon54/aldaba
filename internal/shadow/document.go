// Package shadow holds the configuration documents a box and its server exchange.
package shadow

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"

	"github.com/MauricioLeon54/aldaba/internal/lan"
)

const SchemaVersion = 1

// Desired is docs/contract.md §5 `desired`, written only by the server. AWS deletes a desired
// key the server sets to null, so an absent key and a null one mean the same thing here.
type Desired struct {
	SchemaVersion        int                        `json:"schemaVersion"`
	ConfigVersion        int64                      `json:"configVersion"`
	SiteID               *string                    `json:"siteId"`
	TelemetryIntervalSec *int                       `json:"telemetryIntervalSec"`
	CredentialsVersion   *int64                     `json:"credentialsVersion"`
	Adapters             map[string]json.RawMessage `json:"adapters"`
	Lan                  *desiredLan                `json:"lan"`
}

type desiredLan struct {
	Mode    *string `json:"mode"`
	IP      string  `json:"ip"`
	Netmask string  `json:"netmask"`
}

func PlanLan(desired desiredLan) (lan.Settings, error) {
	switch *desired.Mode {
	case lan.ProtoDHCP:
		return lan.Settings{Proto: lan.ProtoDHCP}, nil
	case lan.ProtoStatic:
		ip := net.ParseIP(desired.IP).To4()
		if ip == nil {
			return lan.Settings{}, errors.New("lan.ip must be an IPv4 address")
		}
		netmask := net.ParseIP(desired.Netmask).To4()
		if netmask == nil {
			return lan.Settings{}, errors.New("lan.netmask must be an IPv4 netmask")
		}
		if ones, bits := net.IPMask(netmask).Size(); bits == 0 || ones == 0 || ones == 32 {
			return lan.Settings{}, errors.New("lan.netmask must be a contiguous netmask")
		}
		return lan.Settings{Proto: lan.ProtoStatic, Ipaddr: ip.String(), Netmask: netmask.String()}, nil
	default:
		return lan.Settings{}, fmt.Errorf("lan.mode %q must be static or dhcp", *desired.Mode)
	}
}

// Reported is docs/contract.md §5 `reported`, written only by the agent. A nil appliedConfigVersion
// (nothing applied yet) and a nil applyError are sent as JSON null, which clears the field.
type Reported struct {
	AppliedConfigVersion *int64  `json:"appliedConfigVersion"`
	ApplyError           *string `json:"applyError"`
	AgentVersion         string  `json:"agentVersion"`
	ImageVersion         string  `json:"imageVersion"`
}

type Update struct {
	State struct {
		Reported Reported `json:"reported"`
	} `json:"state"`
}

type GetAccepted struct {
	State struct {
		Desired json.RawMessage `json:"desired"`
	} `json:"state"`
}

// ReadDeltaConfigVersion is the delta's configVersion, or 0 when the delta does not carry a readable
// one — which the caller treats as unknown, and so as new work.
func ReadDeltaConfigVersion(payload []byte) int64 {
	var delta struct {
		State struct {
			ConfigVersion int64 `json:"configVersion"`
		} `json:"state"`
	}
	if err := json.Unmarshal(payload, &delta); err != nil {
		return 0
	}
	return delta.State.ConfigVersion
}
