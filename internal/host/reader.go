// Package host reads the box's own state: memory, storage, temperature and addresses.
package host

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/MauricioLeon54/aldaba/internal/environment"
)

// Interface names on the GL-MT2500: eth0 is WAN; LAN is the br-lan bridge over eth1 on GL.iNet
// firmware and plain eth1 on some upstream builds.
var (
	wanInterfaces = []string{environment.DefaultWanDevice}
	lanInterfaces = []string{"br-lan", "eth1"}
)

// Reader reads the box's own state. root is "/" on the device and a fixture directory in tests.
type Reader struct {
	Root          string
	storageFreeKb func() (int64, error)
	interfaceIPv4 func(names []string) string
}

func NewReader() Reader {
	return Reader{Root: "/", storageFreeKb: statfsStorageFreeKb, interfaceIPv4: firstInterfaceIPv4}
}

func (reader Reader) readFile(path string) (string, error) {
	contents, err := os.ReadFile(filepath.Join(reader.Root, path))
	return string(contents), err
}

// Snapshot is every value read from the OS for one sample; each is nil when unreadable.
type Snapshot struct {
	UptimeSec         *int64
	LoadAvg1          *float64
	MemTotalKb        *int64
	MemAvailableKb    *int64
	StorageFreeKb     *int64
	TemperatureMilliC *int64
	WanIP             string
	LanIP             string
}

func (reader Reader) Snapshot() Snapshot {
	var snapshot Snapshot
	if raw, err := reader.readFile("proc/uptime"); err == nil {
		snapshot.UptimeSec = optional(parseUptimeSec(raw))
	}
	if raw, err := reader.readFile("proc/loadavg"); err == nil {
		snapshot.LoadAvg1 = optional(parseLoadAvg1(raw))
	}
	if raw, err := reader.readFile("proc/meminfo"); err == nil {
		snapshot.MemTotalKb = optional(parseMemInfoKb(raw, "MemTotal"))
		snapshot.MemAvailableKb = optional(parseMemInfoKb(raw, "MemAvailable"))
	}
	if raw, err := reader.readFile("sys/class/thermal/thermal_zone0/temp"); err == nil {
		snapshot.TemperatureMilliC = optional(strconv.ParseInt(strings.TrimSpace(raw), 10, 64))
	}
	if reader.storageFreeKb != nil {
		snapshot.StorageFreeKb = optional(reader.storageFreeKb())
	}
	if reader.interfaceIPv4 != nil {
		snapshot.WanIP = reader.interfaceIPv4(wanInterfaces)
		snapshot.LanIP = reader.interfaceIPv4(lanInterfaces)
	}
	return snapshot
}

// readImageVersion: an Aldaba image stamps its release; a stock GL.iNet box reports its firmware.
func (reader Reader) ReadImageVersion() string {
	if raw, err := reader.readFile("etc/aldaba-image-release"); err == nil && strings.TrimSpace(raw) != "" {
		return strings.TrimSpace(raw)
	}
	if raw, err := reader.readFile("etc/glversion"); err == nil && strings.TrimSpace(raw) != "" {
		return "stock-glinet-" + strings.TrimSpace(raw)
	}
	return "unknown"
}

func optional[T any](value T, err error) *T {
	if err != nil {
		return nil
	}
	return &value
}

// statfsStorageFreeKb reports the writable overlay, where the agent, its certificates and its
// updates live; "/" when there is no overlay (a bench host or a non-OpenWrt build).
func statfsStorageFreeKb() (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs("/overlay", &stat); err != nil {
		if err := syscall.Statfs("/", &stat); err != nil {
			return 0, err
		}
	}
	return int64(uint64(stat.Bavail) * uint64(stat.Bsize) / 1024), nil
}

func firstInterfaceIPv4(names []string) string {
	for _, name := range names {
		networkInterface, err := net.InterfaceByName(name)
		if err != nil {
			continue
		}
		addresses, err := networkInterface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			if ipNet, ok := address.(*net.IPNet); ok && ipNet.IP.To4() != nil {
				return ipNet.IP.String()
			}
		}
	}
	return ""
}
