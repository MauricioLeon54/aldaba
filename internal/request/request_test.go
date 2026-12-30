package request

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRecentRequestsAreBounded(t *testing.T) {
	var recent Recent
	for index := range recentToKeep * 3 {
		recent.IsNew(fmt.Sprint(index))
	}
	if len(recent.seen) != recentToKeep || len(recent.order) != recentToKeep || recent.IsNew(fmt.Sprint(recentToKeep*3-1)) {
		t.Fatalf("%d remembered", len(recent.seen))
	}
}

func TestMalformedRequestsAreDropped(t *testing.T) {
	for _, payload := range []string{`{`, `{"operation":"pay"}`, `{"requestId":"r1"}`, `{"requestId":"` + strings.Repeat("r", 65) + `","operation":"pay"}`} {
		if _, err := Parse([]byte(payload)); err == nil {
			t.Errorf("expected %s to be refused", payload)
		}
	}
}

func TestRequestTimeoutIsCapped(t *testing.T) {
	number := func(value int) *int { return &value }
	for _, testCase := range []struct {
		requested *int
		want      time.Duration
	}{{nil, defaultRequestTimeout}, {number(0), defaultRequestTimeout}, {number(-5), defaultRequestTimeout}, {number(8000), 8 * time.Second}, {number(1 << 62), maxRequestTimeout}} {
		if got := resolveTimeout(testCase.requested); got != testCase.want {
			t.Errorf("got %v, want %v", got, testCase.want)
		}
	}
}
