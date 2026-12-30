package environment

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

const DefaultWanDevice = "eth0"

var (
	UuidPattern   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	serialPattern = regexp.MustCompile(`^[0-9a-f]{12}$`)
)

// resolveSerial returns the docs/contract.md §1 serial: the WAN MAC, lowercase hex, no separators.
func resolveSerial(override string, readWanMAC func() (string, error)) (string, error) {
	raw := override
	if raw == "" {
		mac, err := readWanMAC()
		if err != nil {
			return "", fmt.Errorf("read WAN MAC for the serial: %w", err)
		}
		raw = mac
	}
	serial := normalizeSerial(raw)
	if !serialPattern.MatchString(serial) {
		return "", fmt.Errorf("serial %q is not a 12-digit hex MAC (ALDABA_SERIAL or /sys/class/net/%s/address)", raw, DefaultWanDevice)
	}
	return serial, nil
}

func normalizeSerial(raw string) string {
	return strings.ToLower(strings.NewReplacer(":", "", "-", "", "\n", "", " ", "").Replace(raw))
}

func ReadWanMACFromSysfs() (string, error) {
	contents, err := os.ReadFile("/sys/class/net/" + DefaultWanDevice + "/address")
	return string(contents), err
}
