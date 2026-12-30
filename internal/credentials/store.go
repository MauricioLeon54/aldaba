// Package credentials fetches the passwords of the site's devices on demand and holds them in memory only.
package credentials

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

// newRequestID is a random UUID v4.
func newRequestID() string {
	var bytes [16]byte
	_, _ = rand.Read(bytes[:]) // never fails (crypto/rand documents it)
	bytes[6] = bytes[6]&0x0f | 0x40
	bytes[8] = bytes[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", bytes[0:4], bytes[4:6], bytes[6:8], bytes[8:10], bytes[10:16])
}

// Store holds the site's credentials and the request that fetches them.
type Store struct {
	Held atomic.Pointer[heldCredentials]

	mu         sync.Mutex
	requestID  string // empty when no request is pending
	wanted     int64  // the version the current configuration names
	attempt    int
	retry      *time.Timer
	generation int
	RetryDelay time.Duration

	Logger  *slog.Logger
	Publish func(ctx context.Context, requestID string) error
	Changed func()
}

func (store *Store) ForAdapter(name string) *adapter.Credentials {
	held := store.Held.Load()
	if held == nil {
		return nil
	}
	return held.byAdapter[name]
}

// follow keeps the held credentials in step with the configuration: dropped when the box leaves its
// site or the site needs none, and asked for when it names a version the box does not hold. A pending
// request for the same version is left alone, so a rate limit on the server cannot lose both.
func (store *Store) Follow(ctx context.Context, hasSiteChanged bool, wantedVersion int64) {
	if hasSiteChanged || wantedVersion == 0 {
		store.drop()
	}
	if wantedVersion == 0 {
		return
	}
	store.mu.Lock()
	held := store.Held.Load()
	isPendingForIt := store.requestID != "" && store.wanted == wantedVersion
	store.wanted = wantedVersion
	store.mu.Unlock()
	if isPendingForIt || (held != nil && held.Version == wantedVersion) {
		return
	}
	store.request(ctx)
}

// resume asks at once after a reconnection, instead of waiting for a retry that may be minutes away.
func (store *Store) Resume(ctx context.Context) {
	store.mu.Lock()
	held := store.Held.Load()
	isMissing := store.wanted != 0 && (held == nil || held.Version != store.wanted)
	store.mu.Unlock()
	if isMissing {
		store.request(ctx)
	}
}

// request supersedes any pending request: only the answer to the latest one is ever accepted.
func (store *Store) request(ctx context.Context) {
	store.mu.Lock()
	store.attempt = 0
	requestID := store.startLocked(ctx)
	store.mu.Unlock()
	store.send(ctx, requestID)
}

// startLocked arms the retry: 30 s, then doubling up to 10 minutes, for as long as the box lacks what
// it should hold. The generation makes a timer that fired while being replaced a no-op.
func (store *Store) startLocked(ctx context.Context) string {
	store.requestID = newRequestID()
	store.stopRetryLocked()
	delay := min(store.RetryDelay<<min(store.attempt, maxCredentialsRetryShift), maxCredentialsRetryDelay)
	generation := store.generation
	store.retry = time.AfterFunc(delay, func() { store.retryRequest(ctx, generation) })
	return store.requestID
}

func (store *Store) stopRetryLocked() {
	store.generation++
	if store.retry != nil {
		store.retry.Stop()
		store.retry = nil
	}
}

func (store *Store) retryRequest(ctx context.Context, generation int) {
	if ctx.Err() != nil {
		return
	}
	store.mu.Lock()
	if generation != store.generation {
		store.mu.Unlock()
		return
	}
	store.attempt++
	requestID := store.startLocked(ctx)
	attempt := store.attempt
	store.mu.Unlock()
	store.Logger.Warn("box.credentials_retry", "requestId", requestID, "attempt", attempt)
	store.send(ctx, requestID)
}

func (store *Store) send(ctx context.Context, requestID string) {
	if err := store.Publish(ctx, requestID); err != nil {
		// The armed retry asks again.
		store.Logger.Warn("box.credentials_request_failed", "requestId", requestID, "message", err.Error())
		return
	}
	store.Logger.Info("box.credentials_requested", "requestId", requestID)
}

func (store *Store) endRequestLocked() {
	store.requestID = ""
	store.attempt = 0
	store.stopRetryLocked()
}

func (store *Store) drop() {
	store.mu.Lock()
	store.wanted = 0
	store.endRequestLocked()
	held := store.Held.Swap(nil)
	store.mu.Unlock()
	if held != nil {
		store.Logger.Info("box.credentials_cleared")
	}
}

// handleAnswer accepts the answer to the latest request only. Logs name the request and the version,
// never a user name or a password.
func (store *Store) HandleAnswer(payload []byte) {
	answer, err := parseAnswer(payload)
	if err != nil {
		store.Logger.Warn("box.credentials_rejected", "requestId", textlimit.Truncate(answer.requestID, 64), "message", err.Error())
		return
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.requestID == "" || answer.requestID != store.requestID {
		store.Logger.Warn("box.credentials_ignored", "requestId", textlimit.Truncate(answer.requestID, 64), "message", "not the latest request")
		return
	}
	if answer.held == nil {
		store.endRequestLocked()
		store.Held.Store(nil)
		store.Logger.Info("box.credentials_cleared", "reason", "server sent none")
		store.Changed()
		return
	}
	if held := store.Held.Load(); held != nil && held.Version > answer.held.Version {
		store.Logger.Warn("box.credentials_ignored", "requestId", answer.requestID, "message", "older than the held version")
		return
	}
	store.Held.Store(answer.held)
	store.Logger.Info("box.credentials_received", "requestId", answer.requestID, "credentialsVersion", answer.held.Version, "adapters", len(answer.held.byAdapter))
	if answer.held.Version == store.wanted {
		store.endRequestLocked()
	} else {
		// Not the version the configuration names: better than none, and the armed retry asks again.
		store.requestID = ""
		store.Logger.Warn("box.credentials_outdated", "credentialsVersion", answer.held.Version, "wantedVersion", store.wanted)
	}
	store.Changed()
}
