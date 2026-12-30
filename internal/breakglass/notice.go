package breakglass

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MauricioLeon54/aldaba/profile"
)

// The notice lives in the session's tmpfs directory, which the teardown removes whole.
func (paths Paths) Motd() string { return filepath.Join(paths.RunDir, "motd") }

func (paths Paths) Expires() string { return filepath.Join(paths.RunDir, "expires") }

// SessionNotice is what the operator needs on screen; nothing secret goes in it.
type SessionNotice struct {
	Profile      profile.Profile
	Serial       string
	AgentVersion string
	TunnelID     string
	ExpiresAt    time.Time
}

func buildSessionNotice(notice SessionNotice) string {
	var text strings.Builder
	fmt.Fprintf(&text, "  %s · emergency session\n\n", notice.Profile.DisplayName)
	fmt.Fprintf(&text, "  Box        %s (agent %s)\n", notice.Serial, notice.AgentVersion)
	fmt.Fprintf(&text, "  Tunnel     %s\n", notice.TunnelID)
	fmt.Fprintf(&text, "  Ends       %s UTC\n\n", notice.ExpiresAt.UTC().Format("2006-01-02 15:04"))
	text.WriteString("  This session is recorded. You are responsible for what you do here.\n")
	text.WriteString("  It ends by itself. Close it from the console when you finish.\n\n")
	commands := [][2]string{
		{"logread -e " + notice.Profile.ServiceName() + " | tail -50", "log of the agent"},
		{"/etc/init.d/" + notice.Profile.ServiceName() + " restart", "restart the agent"},
		{"ip -4 addr", "network addresses"},
	}
	for _, command := range commands {
		fmt.Fprintf(&text, "  %-40s %s\n", command[0], command[1])
	}
	text.WriteString("\n")
	return text.String()
}

// WriteSessionNotice writes the notice into the session's tmpfs directory, so it ends with the
// session's teardown (and with a power cut).
func WriteSessionNotice(paths Paths, notice SessionNotice) error {
	return errors.Join(
		os.WriteFile(paths.Motd(), []byte(buildSessionNotice(notice)), 0o600),
		os.WriteFile(paths.Expires(), []byte(strconv.FormatInt(notice.ExpiresAt.Unix(), 10)+"\n"), 0o600),
	)
}
