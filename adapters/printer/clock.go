package printer

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// bootClock is the time since the box started, which no clock change can move.
type bootClock struct {
	bootID string
	uptime time.Duration
}

// readBootClock returns no bootID where there is none (a developer's Mac): jobs then do not survive a
// restart, which is the safe side.
func readBootClock() bootClock {
	bootID, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	raw, uptimeErr := os.ReadFile("/proc/uptime")
	if fields := strings.Fields(string(raw)); err == nil && uptimeErr == nil && len(fields) > 0 {
		if seconds, err := strconv.ParseFloat(fields[0], 64); err == nil {
			return bootClock{bootID: strings.TrimSpace(string(bootID)), uptime: time.Duration(seconds * float64(time.Second))}
		}
	}
	return bootClock{uptime: time.Since(processStart)}
}

var processStart = time.Now()
