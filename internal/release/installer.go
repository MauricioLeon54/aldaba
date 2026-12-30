// Package release installs signed updates and goes back when a new one does not work.
package release

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/MauricioLeon54/aldaba/internal/command"
	"github.com/MauricioLeon54/aldaba/internal/job"
	"github.com/MauricioLeon54/aldaba/internal/textlimit"
	"github.com/MauricioLeon54/aldaba/internal/version"
)

// VersionFlag makes a program say what it is and exit.
const VersionFlag = "-version"

// VersionLine names the product too, so one product's box never installs another's program.
func VersionLine(serviceName string, version string) string {
	return serviceName + " " + version
}

// Installer replaces the running program with a signed release.
type Installer struct {
	ServiceName string
	KeyPath     string
	DownloadDir string
	Guard       *Guard
	Client      *http.Client
	Runner      command.Runner
	Logger      *slog.Logger
}

// install downloads, verifies and swaps in a release, then exits so procd starts it. The new
// binary reports SUCCEEDED only once it has connected; the start-up guard restores this one if it
// cannot.
func (installer *Installer) Install(ctx context.Context, jobID string, document job.Document) job.Outcome {
	if document.Version == version.Agent {
		return job.Finished(job.Succeeded, map[string]string{"version": version.Agent})
	}
	key, err := loadKey(installer.KeyPath)
	if err != nil {
		return job.FailedBecause(fmt.Errorf("release key: %w", err))
	}
	if installer.Guard.BinaryPath == "" {
		return job.FailedBecause(errors.New("cannot locate the running binary"))
	}

	downloadPath := filepath.Join(installer.DownloadDir, installer.ServiceName+".download")
	defer os.Remove(downloadPath)
	digest, err := download(ctx, installer.Client, document.URL, downloadPath, MaxReleaseBytes)
	if err != nil {
		return job.FailedBecause(err)
	}
	if err := Verify(digest, document.SHA256, document.Signature, key); err != nil {
		installer.Logger.Error("box.update_verification_failed", "jobId", jobID, "version", document.Version, "message", err.Error())
		return job.FailedBecause(err)
	}

	if err := installer.try(ctx, downloadPath, document.Version); err != nil {
		return job.FailedBecause(err)
	}

	// The state goes first: from the moment the new binary is in place, the guard must know.
	if err := writeUpdateState(installer.Guard.StatePath, UpdateState{JobID: jobID, Version: document.Version}); err != nil {
		return job.FailedBecause(fmt.Errorf("write update state: %w", err))
	}
	if err := swap(downloadPath, installer.Guard.BinaryPath); err != nil {
		_ = os.Remove(installer.Guard.StatePath)
		return job.FailedBecause(err)
	}
	installer.Logger.Info("box.update_installed", "jobId", jobID, "version", document.Version)
	return job.Outcome{Update: job.Update{Status: job.InProgress, StatusDetails: map[string]string{"stage": "restarting", "version": document.Version}}, ExitCode: 0}
}

// try runs the verified download once, only to say its version. The start-up guard is part of
// the new program, so it cannot save the box from one that does not start at all, such as a build for
// another processor. That has to be found out before installing it.
func (installer *Installer) try(ctx context.Context, path string, version string) error {
	if err := os.Chmod(path, 0o700); err != nil {
		return err
	}
	output, err := installer.Runner.Run(ctx, path, VersionFlag)
	if err != nil {
		return fmt.Errorf("the release does not start on this box: %w", err)
	}
	if want := VersionLine(installer.ServiceName, version); output != want {
		return fmt.Errorf("the release says it is %q, not %q", textlimit.Truncate(output, 64), want)
	}
	return nil
}
