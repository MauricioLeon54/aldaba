package breakglass

import (
	"strings"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

func TestSessionNoticeShowsTheSessionAndNoSecret(t *testing.T) {
	expiresAt := time.Date(2026, 10, 1, 20, 35, 0, 0, time.UTC)
	notice := buildSessionNotice(SessionNotice{Profile: testkit.Profile, Serial: "0200c0ffee01", AgentVersion: "0.2.8", TunnelID: "tunnel-1", ExpiresAt: expiresAt})
	for _, want := range []string{
		"Demo Box", "0200c0ffee01", "0.2.8", "tunnel-1", "2026-10-01 20:35 UTC",
		"This session is recorded. You are responsible for what you do here.",
		"It ends by itself. Close it from the console when you finish.",
		"logread -e demo-box | tail -50", "/etc/init.d/demo-box restart", "ip -4 addr",
	} {
		if !strings.Contains(notice, want) {
			t.Errorf("notice lacks %q:\n%s", want, notice)
		}
	}
	if strings.Contains(notice, "box.env") {
		t.Error("the notice points at the file that holds secrets")
	}
}
