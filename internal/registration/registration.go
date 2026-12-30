// Package registration gives a new box its own certificate the first time it starts.
package registration

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/atomicfile"
	"github.com/MauricioLeon54/aldaba/internal/environment"
)

const (
	provisioningAttemptTimeout = 60 * time.Second
	firstProvisioningBackoff   = 30 * time.Second
	maxProvisioningBackoff     = 10 * time.Minute
)

// storeDeviceCredentials writes the key before the certificate: the certificate's presence is what
// tells the next start it is provisioned, so a crash in between just provisions again. The claim
// key goes last, once the box no longer needs it.
func storeDeviceCredentials(env environment.Settings, credentials deviceCredentials) error {
	if err := atomicfile.Write(env.DeviceKeyPath(), []byte(credentials.privateKey), 0o600); err != nil {
		return err
	}
	if err := atomicfile.Write(env.DeviceCertPath(), []byte(credentials.certificatePem), 0o600); err != nil {
		return err
	}
	if err := os.Remove(env.ClaimKeyPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete claim key: %w", err)
	}
	return nil
}

func nextProvisioningBackoff(current time.Duration) time.Duration {
	return min(current*2, maxProvisioningBackoff)
}

// untilDone retries until the box has its own certificate: a box powered on before its
// serial is registered succeeds by itself once someone registers it (docs/contract.md §9.4).
func untilDone(ctx context.Context, env environment.Settings, logger *slog.Logger) error {
	backoff := firstProvisioningBackoff
	for {
		err := once(ctx, env, logger)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logger.Warn("box.provisioning_failed", "message", err.Error(), "isRefused", errors.Is(err, errRefused), "retryInSec", int(backoff.Seconds()))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = nextProvisioningBackoff(backoff)
	}
}

// EnsureIdentity provisions by claim when the box has no certificate of its own yet. A bench
// kit against a plain broker has no provisioning API: its device certificate is installed by hand.
func EnsureIdentity(ctx context.Context, env environment.Settings, logger *slog.Logger) error {
	if _, err := os.Stat(env.DeviceCertPath()); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if env.IsBench() {
		return fmt.Errorf("bench mode needs %s installed by hand", env.DeviceCertPath())
	}
	logger.Info("box.provisioning", "clientId", "claim-"+env.Serial)
	return untilDone(ctx, env, logger)
}
