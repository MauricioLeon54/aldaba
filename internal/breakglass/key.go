package breakglass

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Paths are the files a session touches. runDir is on tmpfs (/var/run is /tmp/run on
// OpenWrt), so a power cut erases the session key with it.
type Paths struct {
	RunDir string
	// authorizedKeys is the file OpenWrt's dropbear reads for root. During a session it is a symlink
	// into runDir; any file that was there (the bench key) is kept beside it and restored afterwards.
	authorizedKeys string
	hostKeyDir     string
	procRoot       string
}

var defaultPaths = Paths{
	RunDir:         "/var/run/aldaba-breakglass",
	authorizedKeys: "/etc/dropbear/authorized_keys",
	hostKeyDir:     "/etc/dropbear",
	procRoot:       "/proc",
}

func (paths Paths) sessionKeys() string {
	return filepath.Join(paths.RunDir, "authorized_keys")
}

func (paths Paths) pidFile() string { return filepath.Join(paths.RunDir, "dropbear.pid") }

func (paths Paths) savedKeys() string { return paths.authorizedKeys + savedKeysSuffix }

// installSessionKey makes publicKey the session's authorized key. A key file already in place (the
// bench kit's) is moved aside and its lines kept in the session file, so bench access survives.
func installSessionKey(paths Paths, publicKey string) error {
	if err := os.MkdirAll(paths.RunDir, 0o700); err != nil {
		return err
	}
	var existing []byte
	info, err := os.Lstat(paths.authorizedKeys)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	case info.Mode().IsRegular():
		if existing, err = os.ReadFile(paths.authorizedKeys); err != nil {
			return err
		}
		if _, err := os.Lstat(paths.savedKeys()); err == nil {
			return fmt.Errorf("%s already exists", paths.savedKeys())
		}
		if err := os.Rename(paths.authorizedKeys, paths.savedKeys()); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%s is not a regular file", paths.authorizedKeys)
	}
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		existing = append(existing, '\n')
	}
	if err := os.WriteFile(paths.sessionKeys(), append(existing, publicKey+"\n"...), 0o600); err != nil {
		return err
	}
	link := paths.authorizedKeys + ".aldaba-link"
	_ = os.Remove(link)
	if err := os.Symlink(paths.sessionKeys(), link); err != nil {
		return err
	}
	return os.Rename(link, paths.authorizedKeys)
}

// removeSessionKey undoes installSessionKey, and is safe on a box where it never ran. It leaves no
// trace of the session key: the symlink, the tmpfs file and the directory all go.
func removeSessionKey(paths Paths) error {
	var errs []error
	if target, err := os.Readlink(paths.authorizedKeys); err == nil && target == paths.sessionKeys() {
		errs = append(errs, os.Remove(paths.authorizedKeys))
	}
	if _, err := os.Lstat(paths.savedKeys()); err == nil {
		if _, err := os.Lstat(paths.authorizedKeys); errors.Is(err, os.ErrNotExist) {
			errs = append(errs, os.Rename(paths.savedKeys(), paths.authorizedKeys))
		} else {
			errs = append(errs, fmt.Errorf("%s is in place, leaving %s", paths.authorizedKeys, paths.savedKeys()))
		}
	}
	if err := os.RemoveAll(paths.RunDir); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
