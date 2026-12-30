// Package lan reads and changes the box's address on the customer's network.
package lan

import (
	"context"
	"fmt"

	"github.com/MauricioLeon54/aldaba/internal/command"
)

// Settings is the part of OpenWrt's network.lan the shadow controls. For DHCP only proto matters:
// the address is whatever the site's DHCP server hands out.
type Settings struct {
	Proto   string
	Ipaddr  string
	Netmask string
}

const (
	ProtoStatic = "static"
	ProtoDHCP   = "dhcp"
)

func (settings Settings) Matches(other Settings) bool {
	if settings.Proto != other.Proto {
		return false
	}
	return settings.Proto != ProtoStatic || (settings.Ipaddr == other.Ipaddr && settings.Netmask == other.Netmask)
}

func (settings Settings) String() string {
	if settings.Proto == ProtoStatic {
		return fmt.Sprintf("static %s/%s", settings.Ipaddr, settings.Netmask)
	}
	return settings.Proto
}

// Controller reads and writes the box's LAN (the site's network) address.
type Controller interface {
	Current(ctx context.Context) (Settings, error)
	Apply(ctx context.Context, settings Settings) error
}

// Uci drives OpenWrt's network.lan through uci. It never touches WAN, routes or the firewall:
// box-network.sh set those once, and a shadow must not be able to undo them.
type Uci struct {
	Runner command.Runner
}

func (lan Uci) Current(ctx context.Context) (Settings, error) {
	proto, err := lan.Runner.Run(ctx, "uci", "-q", "get", "network.lan.proto")
	if err != nil {
		return Settings{}, err
	}
	// ipaddr and netmask are legitimately absent under DHCP.
	ipaddr, _ := lan.Runner.Run(ctx, "uci", "-q", "get", "network.lan.ipaddr")
	netmask, _ := lan.Runner.Run(ctx, "uci", "-q", "get", "network.lan.netmask")
	return Settings{Proto: proto, Ipaddr: ipaddr, Netmask: netmask}, nil
}

// apply writes the settings and reloads the network. Under DHCP the LAN must never become a second
// default route or DNS source: WAN stays the only way out.
func (lan Uci) Apply(ctx context.Context, settings Settings) error {
	var commands [][]string
	switch settings.Proto {
	case ProtoStatic:
		commands = [][]string{
			{"uci", "set", "network.lan.proto=static"},
			{"uci", "set", "network.lan.ipaddr=" + settings.Ipaddr},
			{"uci", "set", "network.lan.netmask=" + settings.Netmask},
			{"uci", "-q", "delete", "network.lan.defaultroute"},
			{"uci", "-q", "delete", "network.lan.peerdns"},
		}
	case ProtoDHCP:
		commands = [][]string{
			{"uci", "set", "network.lan.proto=dhcp"},
			{"uci", "-q", "delete", "network.lan.ipaddr"},
			{"uci", "-q", "delete", "network.lan.netmask"},
			{"uci", "set", "network.lan.defaultroute=0"},
			{"uci", "set", "network.lan.peerdns=0"},
		}
	default:
		return fmt.Errorf("unsupported LAN proto %q", settings.Proto)
	}
	for _, command := range commands {
		_, err := lan.Runner.Run(ctx, command[0], command[1:]...)
		// Deleting an option that is not set is not a failure.
		if err != nil && command[2] != "delete" {
			return err
		}
	}
	if _, err := lan.Runner.Run(ctx, "uci", "commit", "network"); err != nil {
		return err
	}
	_, err := lan.Runner.Run(ctx, "/etc/init.d/network", "reload")
	return err
}
