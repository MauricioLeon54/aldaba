package textlimit

import (
	"testing"
)

func TestTruncateNeverSplitsARune(t *testing.T) {
	if got := Truncate("añb", 2); got != "a" {
		t.Errorf("got %q", got)
	}
	if got := Truncate("abc", 5); got != "abc" {
		t.Errorf("got %q", got)
	}
}
