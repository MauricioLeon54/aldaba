package lan

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

func TestUciLanWritesStaticAndDhcpWithoutAGateway(t *testing.T) {
	cases := map[Settings][]string{
		{Proto: "static", Ipaddr: "192.168.1.50", Netmask: "255.255.255.0"}: {
			"uci set network.lan.proto=static", "uci set network.lan.ipaddr=192.168.1.50", "uci set network.lan.netmask=255.255.255.0",
			"uci -q delete network.lan.defaultroute", "uci -q delete network.lan.peerdns", "uci commit network", "/etc/init.d/network reload",
		},
		{Proto: "dhcp"}: {
			"uci set network.lan.proto=dhcp", "uci -q delete network.lan.ipaddr", "uci -q delete network.lan.netmask",
			"uci set network.lan.defaultroute=0", "uci set network.lan.peerdns=0", "uci commit network", "/etc/init.d/network reload",
		},
	}
	for settings, want := range cases {
		runner := &testkit.RecordingRunner{Fail: map[string]error{"uci -q delete network.lan.ipaddr": errors.New("not set")}}
		if err := (Uci{Runner: runner}).Apply(context.Background(), settings); err != nil {
			t.Fatalf("%s: %v", settings, err)
		}
		if strings.Join(runner.Commands, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s:\n%s", settings, strings.Join(runner.Commands, "\n"))
		}
	}
}

func TestUciLanReadsTheCurrentSettings(t *testing.T) {
	runner := &testkit.RecordingRunner{Outputs: map[string]string{
		"uci -q get network.lan.proto":   "static",
		"uci -q get network.lan.ipaddr":  "192.168.8.1",
		"uci -q get network.lan.netmask": "255.255.255.0",
	}}
	settings, err := (Uci{Runner: runner}).Current(context.Background())
	if err != nil || settings != (Settings{Proto: "static", Ipaddr: "192.168.8.1", Netmask: "255.255.255.0"}) {
		t.Fatalf("unexpected settings %+v, %v", settings, err)
	}
}
