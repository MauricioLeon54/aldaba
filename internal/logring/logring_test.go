package logring

import (
	"strings"
	"testing"
)

func TestLogRingKeepsTheLastLines(t *testing.T) {
	ring := New(3)
	for _, line := range []string{"1\n", "2\n", "3\n", "4\n"} {
		_, _ = ring.Write([]byte(line))
	}
	if got := strings.Join(ring.Lines(), ","); got != "2,3,4" {
		t.Fatalf("got %s", got)
	}
}
