package login

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/breakglass"
	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

func testLoginPaths(t *testing.T) paths {
	dir := t.TempDir()
	return paths{
		banner:        filepath.Join(dir, "banner"),
		bannerBackup:  filepath.Join(dir, "banner.glinet"),
		profileScript: filepath.Join(dir, "profile.d", "aldaba-breakglass.sh"),
	}
}

func TestInstallLoginFilesBacksUpTheFirmwareBannerOnceAndIsIdempotent(t *testing.T) {
	paths := testLoginPaths(t)
	session := breakglass.Paths{RunDir: filepath.Join(t.TempDir(), "run")}
	brandBanner := testkit.Profile.LoginBanner()
	const firmwareBanner = "OpenWrt 21.02-SNAPSHOT\n"
	if err := os.WriteFile(paths.banner, []byte(firmwareBanner), 0o644); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := Install(brandBanner, paths, session); err != nil {
			t.Fatal(err)
		}
	}
	if banner, _ := os.ReadFile(paths.banner); string(banner) != brandBanner {
		t.Errorf("banner %q", banner)
	}
	if backup, _ := os.ReadFile(paths.bannerBackup); string(backup) != firmwareBanner {
		t.Errorf("backup %q", backup)
	}
	if script, _ := os.ReadFile(paths.profileScript); string(script) != buildProfileScript(session) {
		t.Errorf("profile script %q", script)
	}

	// Unchanged content is not rewritten (no flash writes on every start).
	past := time.Now().Add(-time.Hour)
	_ = os.Chtimes(paths.banner, past, past)
	if err := Install(brandBanner, paths, session); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(paths.banner); !info.ModTime().Equal(past) {
		t.Error("an unchanged banner was rewritten")
	}

	// A banner changed later (a firmware upgrade) is replaced again; the first backup stays.
	_ = os.WriteFile(paths.banner, []byte("something else\n"), 0o644)
	if err := Install(brandBanner, paths, session); err != nil {
		t.Fatal(err)
	}
	if backup, _ := os.ReadFile(paths.bannerBackup); string(backup) != firmwareBanner {
		t.Errorf("the backup was overwritten: %q", backup)
	}
	if banner, _ := os.ReadFile(paths.banner); string(banner) != brandBanner {
		t.Errorf("banner %q", banner)
	}
}

// The profile script is sourced by /etc/profile on every login: it must print nothing and fail
// nothing without a session, and print the notice and the time left with one.
func TestProfileScriptPrintsTheNoticeOnlyDuringASession(t *testing.T) {
	session := breakglass.Paths{RunDir: filepath.Join(t.TempDir(), "run")}
	script := filepath.Join(t.TempDir(), "aldaba-breakglass.sh")
	if err := os.WriteFile(script, []byte(buildProfileScript(session)), 0o644); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buildProfileScript(session), "od ") || strings.Contains(buildProfileScript(session), "exit") {
		t.Error("the script uses od or exits the login shell")
	}
	source := func() (string, string) {
		command := exec.Command("sh", "-c", ". "+script+"; echo sourced")
		var stderr strings.Builder
		command.Stderr = &stderr
		output, err := command.Output()
		if err != nil {
			t.Fatalf("sourcing failed: %v %s", err, stderr.String())
		}
		return string(output), stderr.String()
	}

	if output, stderr := source(); output != "sourced\n" || stderr != "" {
		t.Errorf("without a session: %q %q", output, stderr)
	}

	if err := os.MkdirAll(session.RunDir, 0o700); err != nil {
		t.Fatal(err)
	}
	notice := breakglass.SessionNotice{Profile: testkit.Profile, Serial: "0200c0ffee01", AgentVersion: "0.2.8", TunnelID: "tunnel-1", ExpiresAt: time.Now().Add(30*time.Minute + 30*time.Second)}
	if err := breakglass.WriteSessionNotice(session, notice); err != nil {
		t.Fatal(err)
	}
	output, stderr := source()
	if !strings.Contains(output, "0200c0ffee01") || !strings.Contains(output, "30 min left") || stderr != "" {
		t.Errorf("with a session: %q %q", output, stderr)
	}
}
