package printer

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MauricioLeon54/aldaba/adapter"
)

func TestDiscoverFindsThePrintersOfTheBoxsNetwork(t *testing.T) {
	printer := startPrinter(t, "127.0.0.1:0", nil)
	arp := filepath.Join(t.TempDir(), "arp")
	_ = os.WriteFile(arp, []byte("IP address       HW type     Flags       HW address            Mask     Device\n127.0.0.1        0x1         0x2         AA:BB:cc:00:00:01     *        eth1\n127.0.0.9        0x1         0x0         00:00:00:00:00:00     *        eth1\n"), 0o600)

	box := newBox(t, t.TempDir(), "boot", nil)
	// The box is 127.0.0.2 here, so 127.0.0.1 is one of its neighbours.
	box.service.search = search{networks: func() ([]netip.Prefix, error) { return []netip.Prefix{netip.MustParsePrefix("127.0.0.2/30")}, nil }, port: printer.listener.Addr().(*net.TCPAddr).Port, arpPath: arp}
	answer, err := box.service.Handle(t.Context(), adapter.Request{Operation: "discover"})
	if err != nil {
		t.Fatal(err)
	}
	want := []found{{Host: "127.0.0.1", Port: box.service.search.port, MAC: "aa:bb:cc:00:00:01"}}
	if got := answer.(discovered).Printers; !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// Looking must not print.
	printer.awaitPrinted(t)
}

func TestDiscoverNamesTheConfiguredOnesWithoutTouchingThem(t *testing.T) {
	address := closedAddress(t)
	box := newBox(t, t.TempDir(), "boot", map[string]string{"kitchen": address})
	parsed := netip.MustParseAddrPort(address)
	box.service.search = search{networks: func() ([]netip.Prefix, error) { return []netip.Prefix{netip.MustParsePrefix("127.0.0.2/30")}, nil }, port: int(parsed.Port())}
	answer, err := box.service.Handle(t.Context(), adapter.Request{Operation: "discover"})
	if got := answer.(discovered).Printers; err != nil || len(got) != 1 || got[0].PrinterID != "kitchen" {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestDiscoverIsBounded(t *testing.T) {
	hosts := hostsOf([]netip.Prefix{netip.MustParsePrefix("10.1.2.3/8"), netip.MustParsePrefix("10.1.2.4/24"), netip.MustParsePrefix("192.168.1.1/32")})
	if len(hosts) != 252 || slices.Contains(hosts, netip.MustParseAddr("10.1.2.3")) || slices.Contains(hosts, netip.MustParseAddr("10.1.2.255")) || slices.Contains(hosts, netip.MustParseAddr("10.1.3.1")) {
		t.Errorf("%d addresses, from %s to %s", len(hosts), hosts[0], hosts[len(hosts)-1])
	}
	box := newBox(t, t.TempDir(), "boot", nil)
	box.service.search.networks = func() ([]netip.Prefix, error) { return nil, errors.New("no network") }
	if _, err := box.service.Handle(t.Context(), adapter.Request{Operation: "discover"}); err == nil {
		t.Error("expected the error")
	}
}
