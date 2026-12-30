package host

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

func parseUptimeSec(raw string) (int64, error) {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return 0, errors.New("empty /proc/uptime")
	}
	seconds, err := strconv.ParseFloat(fields[0], 64)
	return int64(seconds), err
}

func parseLoadAvg1(raw string) (float64, error) {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return 0, errors.New("empty /proc/loadavg")
	}
	return strconv.ParseFloat(fields[0], 64)
}

// parseMemInfoKb reads one "Key:   1234 kB" line of /proc/meminfo.
func parseMemInfoKb(raw string, key string) (int64, error) {
	for line := range strings.Lines(raw) {
		name, value, found := strings.Cut(line, ":")
		if !found || name != key {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) == 0 {
			break
		}
		return strconv.ParseInt(fields[0], 10, 64)
	}
	return 0, fmt.Errorf("%s not in /proc/meminfo", key)
}
