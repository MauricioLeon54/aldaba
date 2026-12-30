package agent

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/MauricioLeon54/aldaba/internal/job"
	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

const (
	maxDiagnosticsBytes = 8 * 1024
	recentLogLines      = 20
	rebootingStage      = "rebooting"
)

// collectDiagnostics is a bounded snapshot: every value at most 1 KB, all of it at most 8 KB. It
// holds routes, addresses, storage, temperature and the agent's own last log lines; nothing a
// device answered and nothing secret, because the agent never logs either.
func (boxAgent *agent) collectDiagnostics(ctx context.Context) map[string]string {
	commandOutput := func(name string, args ...string) string {
		output, err := boxAgent.runner.Run(ctx, name, args...)
		if err != nil {
			return "unavailable: " + err.Error()
		}
		return output
	}
	snapshot := boxAgent.host.Snapshot()
	details := map[string]string{
		"routes":        commandOutput("ip", "route"),
		"interfaces":    commandOutput("ip", "-4", "addr"),
		"storage":       commandOutput("df", "-k", "/overlay", "/tmp"),
		"temperature":   "unknown",
		"recentLog":     strings.Join(boxAgent.recentLog.Lines(), "\n"),
		"configVersion": strconv.FormatInt(boxAgent.config.Load().ConfigVersion, 10),
	}
	if snapshot.TemperatureMilliC != nil {
		details["temperature"] = strconv.FormatInt(*snapshot.TemperatureMilliC, 10) + " mC"
	}
	return boundDiagnostics(details, job.MaxDetailBytes, maxDiagnosticsBytes)
}

// boundDiagnostics enforces both limits. The log keeps its newest lines; everything else keeps
// its beginning.
func boundDiagnostics(details map[string]string, maxValueBytes int, maxTotalBytes int) map[string]string {
	bounded := make(map[string]string, len(details))
	keys := make([]string, 0, len(details))
	for key, value := range details {
		if key == "recentLog" {
			bounded[key] = textlimit.TruncateHead(value, maxValueBytes)
		} else {
			bounded[key] = textlimit.Truncate(value, maxValueBytes)
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	total := 0
	for _, key := range keys {
		total += len(key) + len(bounded[key])
	}
	// Shrink the largest values first until the whole map fits.
	for total > maxTotalBytes {
		largest := keys[0]
		for _, key := range keys {
			if len(bounded[key]) > len(bounded[largest]) {
				largest = key
			}
		}
		excess := total - maxTotalBytes
		shrunk := textlimit.Truncate(bounded[largest], max(0, len(bounded[largest])-excess))
		if largest == "recentLog" {
			shrunk = textlimit.TruncateHead(bounded[largest], max(0, len(bounded[largest])-excess))
		}
		total -= len(bounded[largest]) - len(shrunk)
		bounded[largest] = shrunk
	}
	return bounded
}
