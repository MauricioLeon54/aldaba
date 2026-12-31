package printer

import (
	"bufio"
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// search is replaced by tests.
type search struct {
	networks func() ([]netip.Prefix, error)
	port     int
	arpPath  string
}

var defaultSearch = search{networks: ownNetworks, port: defaultPort, arpPath: "/proc/net/arp"}

const (
	// smallestSearchedPrefix keeps a wrong netmask from turning a search into thousands of connections.
	smallestSearchedPrefix = 24
	searchTimeout          = 500 * time.Millisecond
	searchesAtOnce         = 64
)

// found is a device with the printers' port open. Whether it is the kitchen's, a person says.
type found struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	// MAC helps to give the printer a fixed address in the site's router.
	MAC string `json:"mac,omitempty"`
	// PrinterID is the configured printer at that address. It was not touched: it may be printing.
	PrinterID string `json:"printerId,omitempty"`
}

type discovered struct {
	Printers []found `json:"printers"`
}

// discover looks for printers on the box's own networks. The request says nothing about where to look, so
// it cannot be used to reach anything else.
func (service *service) discover(ctx context.Context) (discovered, error) {
	networks, err := service.search.networks()
	if err != nil {
		return discovered{}, err
	}
	configured := map[string]string{}
	for id, printer := range service.printers {
		configured[printer.address] = id
	}
	addresses := make(chan netip.Addr)
	var mu sync.Mutex
	result := discovered{Printers: []found{}}
	var searches sync.WaitGroup
	for range searchesAtOnce {
		searches.Go(func() {
			for address := range addresses {
				one := found{Host: address.String(), Port: service.search.port}
				one.PrinterID = configured[net.JoinHostPort(one.Host, strconv.Itoa(one.Port))]
				if one.PrinterID == "" && !service.answers(ctx, address) {
					continue
				}
				mu.Lock()
				result.Printers = append(result.Printers, one)
				mu.Unlock()
			}
		})
	}
	for _, address := range hostsOf(networks) {
		if ctx.Err() != nil {
			break
		}
		addresses <- address
	}
	close(addresses)
	searches.Wait()
	if err := ctx.Err(); err != nil {
		return discovered{}, err
	}
	macs := readARP(service.search.arpPath)
	for index := range result.Printers {
		result.Printers[index].MAC = macs[result.Printers[index].Host]
	}
	slices.SortFunc(result.Printers, func(first found, second found) int {
		return netip.MustParseAddr(first.Host).Compare(netip.MustParseAddr(second.Host))
	})
	return result, nil
}

func (service *service) answers(ctx context.Context, address netip.Addr) bool {
	connection, err := (&net.Dialer{Timeout: searchTimeout}).DialContext(ctx, "tcp", netip.AddrPortFrom(address, uint16(service.search.port)).String())
	if err != nil {
		return false
	}
	_ = connection.Close()
	return true
}

// ownNetworks are the private IPv4 networks of the box's ports, with the box's address in each.
func ownNetworks() ([]netip.Prefix, error) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var networks []netip.Prefix
	for _, address := range addresses {
		if prefix, err := netip.ParsePrefix(address.String()); err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
			networks = append(networks, prefix)
		}
	}
	return networks, nil
}

// hostsOf lists every address of the networks once, without the box's own.
func hostsOf(networks []netip.Prefix) []netip.Addr {
	seen := map[netip.Addr]bool{}
	for _, network := range networks {
		seen[network.Addr()] = true
	}
	var hosts []netip.Addr
	for _, network := range networks {
		bits := max(network.Bits(), smallestSearchedPrefix)
		first := netip.PrefixFrom(network.Addr(), bits).Masked().Addr().As4()
		size := uint32(1) << (32 - bits)
		for offset := uint32(1); offset+1 < size; offset++ {
			var raw [4]byte
			binary.BigEndian.PutUint32(raw[:], binary.BigEndian.Uint32(first[:])+offset)
			if host := netip.AddrFrom4(raw); !seen[host] {
				seen[host] = true
				hosts = append(hosts, host)
			}
		}
	}
	return hosts
}

// readARP is Linux's table of who answered at each address. Anywhere else there is none, which is fine.
func readARP(path string) map[string]string {
	macs := map[string]string{}
	file, err := os.Open(path)
	if err != nil {
		return macs
	}
	defer file.Close()
	for lines := bufio.NewScanner(file); lines.Scan(); {
		if fields := strings.Fields(lines.Text()); len(fields) >= 4 && strings.Count(fields[3], ":") == 5 && fields[3] != "00:00:00:00:00:00" {
			macs[fields[0]] = strings.ToLower(fields[3])
		}
	}
	return macs
}
