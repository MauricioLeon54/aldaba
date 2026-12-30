// Package login writes what a person sees when they open a shell on the box.
package login

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/MauricioLeon54/aldaba/internal/breakglass"
)

// What a root login on the box shows (docs/contract.md §8): the product's banner, and while a break-glass
// session is open, a notice saying whose box this is, until when, and what is safe to run.
// OpenWrt's /etc/profile prints /etc/banner and then sources /etc/profile.d/*.sh.

type paths struct {
	banner string
	// bannerBackup keeps the firmware's own banner, written once and never overwritten.
	bannerBackup  string
	profileScript string
}

var DefaultPaths = paths{
	banner:        "/etc/banner",
	bannerBackup:  "/etc/banner.glinet",
	profileScript: "/etc/profile.d/aldaba-breakglass.sh",
}

// buildProfileScript prints the session notice at login. It stays installed: without a session the
// notice file does not exist and it prints nothing. It must never exit, since /etc/profile sources
// it, and it uses only ash and busybox date (no od, no awk), so it cannot add a login error.
func buildProfileScript(session breakglass.Paths) string {
	return fmt.Sprintf(`# Installed by the box agent (Aldaba, docs/contract.md §8). Prints the break-glass notice while a session is open.
if [ -r '%[1]s' ]; then
	cat '%[1]s'
	if [ -r '%[2]s' ]; then
		_aldaba_expires=$(cat '%[2]s')
		_aldaba_left=$(( (_aldaba_expires - $(date +%%s)) / 60 ))
		echo "  Ends at $(date -d "@$_aldaba_expires" +%%H:%%M 2>/dev/null) local time, ${_aldaba_left} min left."
		echo
		unset _aldaba_expires _aldaba_left
	fi
fi
`, session.Motd(), session.Expires())
}

// Install writes the banner and the profile.d script, only when their content differs, so
// a restart does not rewrite flash. The firmware's banner is backed up once before the first change.
func Install(banner string, paths paths, session breakglass.Paths) error {
	if err := backupOnce(banner, paths.banner, paths.bannerBackup); err != nil {
		return err
	}
	return errors.Join(
		writeIfChanged(paths.banner, []byte(banner), 0o644),
		writeIfChanged(paths.profileScript, []byte(buildProfileScript(session)), 0o644),
	)
}

func backupOnce(banner string, path string, backup string) error {
	if _, err := os.Lstat(backup); err == nil {
		return nil
	}
	original, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if string(original) == banner {
		return nil
	}
	return writeIfChanged(backup, original, 0o644)
}

// writeIfChanged replaces path atomically (temp file + rename) unless it already holds content.
func writeIfChanged(path string, content []byte, mode os.FileMode) error {
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, content) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temporary := path + ".aldaba-tmp"
	if err := os.WriteFile(temporary, content, mode); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}
