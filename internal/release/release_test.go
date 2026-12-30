package release

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/job"
	"github.com/MauricioLeon54/aldaba/internal/testkit"
	"github.com/MauricioLeon54/aldaba/internal/version"
)

// releaseSigner stands in for KMS: ECDSA_SHA_256 over a digest, DER-encoded.
type releaseSigner struct {
	key *ecdsa.PrivateKey
}

func newReleaseSigner(t *testing.T) releaseSigner {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return releaseSigner{key: key}
}

func (signer releaseSigner) sign(t *testing.T, artifact []byte) (sha256Hex string, signatureBase64 string) {
	t.Helper()
	digest := sha256.Sum256(artifact)
	signature, err := ecdsa.SignASN1(rand.Reader, signer.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(digest[:]), base64.StdEncoding.EncodeToString(signature)
}

func (signer releaseSigner) writePublicKey(t *testing.T, path string) {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&signer.key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyReleaseNeedsBothTheHashAndTheSignature(t *testing.T) {
	signer := newReleaseSigner(t)
	impostor := newReleaseSigner(t)
	artifact := []byte("agent 0.2.0")
	digest := sha256.Sum256(artifact)
	sha256Hex, signature := signer.sign(t, artifact)
	_, impostorSignature := impostor.sign(t, artifact)
	_, otherArtifactSignature := signer.sign(t, []byte("agent 0.2.1"))

	cases := []struct {
		name      string
		sha256Hex string
		signature string
		wantError string
	}{
		{"valid", sha256Hex, signature, ""},
		{"valid with an uppercase hash", strings.ToUpper(sha256Hex), signature, ""},
		{"hash of another artifact", strings.Repeat("0", 64), signature, "sha256"},
		{"signed by another key", sha256Hex, impostorSignature, "signature does not verify"},
		{"signature of another artifact", sha256Hex, otherArtifactSignature, "signature does not verify"},
		{"signature not base64", sha256Hex, "!!!", "base64"},
		{"empty signature", sha256Hex, "", "signature does not verify"},
	}
	for _, testCase := range cases {
		err := Verify(digest[:], testCase.sha256Hex, testCase.signature, &signer.key.PublicKey)
		if testCase.wantError == "" && err != nil {
			t.Errorf("%s: %v", testCase.name, err)
		}
		if testCase.wantError != "" && (err == nil || !strings.Contains(err.Error(), testCase.wantError)) {
			t.Errorf("%s: expected %q, got %v", testCase.name, testCase.wantError, err)
		}
	}
}

func TestLoadReleaseKeyAcceptsOnlyAP256PublicKey(t *testing.T) {
	directory := t.TempDir()
	signer := newReleaseSigner(t)
	p256Path := filepath.Join(directory, "p256.pem")
	signer.writePublicKey(t, p256Path)
	if key, err := loadKey(p256Path); err != nil || !key.Equal(&signer.key.PublicKey) {
		t.Fatalf("P-256 key: %v", err)
	}

	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	rsaDER, _ := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	p384Key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	p384DER, _ := x509.MarshalPKIXPublicKey(&p384Key.PublicKey)
	for name, contents := range map[string][]byte{
		"rsa.pem":   pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: rsaDER}),
		"p384.pem":  pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: p384DER}),
		"empty.pem": nil,
	} {
		path := filepath.Join(directory, name)
		_ = os.WriteFile(path, contents, 0o644)
		if _, err := loadKey(path); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
}

func TestDecideStartup(t *testing.T) {
	cases := []struct {
		name         string
		state        *UpdateState
		wantAction   startupAction
		wantAttempts int
		wantReason   string
	}{
		{"no update in flight", nil, startupNormal, 0, ""},
		{"first start of the new version", &UpdateState{JobID: "j", Version: "0.2.0"}, startupVerifyUpdate, 1, ""},
		{"third start of the new version", &UpdateState{JobID: "j", Version: "0.2.0", Attempts: 2}, startupVerifyUpdate, 3, ""},
		{"fourth start rolls back", &UpdateState{JobID: "j", Version: "0.2.0", Attempts: 3}, startupRollBack, 4, "started 3 times"},
		{"previous binary after a rollback", &UpdateState{JobID: "j", Version: "0.2.0", RolledBack: true, Reason: "r"}, startupReportFailure, 0, "r"},
		{"swap never happened", &UpdateState{JobID: "j", Version: "0.3.0"}, startupReportFailure, 0, "did not take effect"},
	}
	for _, testCase := range cases {
		action, next := decideStartup(testCase.state, "0.2.0")
		if action != testCase.wantAction || next.Attempts != testCase.wantAttempts || !strings.Contains(next.Reason, testCase.wantReason) {
			t.Errorf("%s: got %d %+v", testCase.name, action, next)
		}
	}
}

// installedBinary lays out a fake /usr/bin/demo-box with a .prev next to it.
func installedBinary(t *testing.T, current string, previous string) (directory string, binaryPath string) {
	t.Helper()
	directory = t.TempDir()
	binaryPath = filepath.Join(directory, "demo-box")
	_ = os.WriteFile(binaryPath, []byte(current), 0o755)
	if previous != "" {
		_ = os.WriteFile(binaryPath+".prev", []byte(previous), 0o755)
	}
	return directory, binaryPath
}

func TestGuardConfirmsANewVersionThatConnects(t *testing.T) {
	directory, binaryPath := installedBinary(t, "new", "old")
	statePath := filepath.Join(directory, "update-state.json")
	_ = writeUpdateState(statePath, UpdateState{JobID: "job-1", Version: "0.2.0"})
	guard := &Guard{StatePath: statePath, BinaryPath: binaryPath, connectBy: time.Hour}

	if err := guard.Start("0.2.0", func(error) { t.Error("deadline must not fire") }); err != nil {
		t.Fatal(err)
	}
	if state, _ := readUpdateState(statePath); state.Attempts != 1 {
		t.Errorf("attempt not recorded: %+v", state)
	}
	jobID, update, hasOutcome := guard.PendingOutcome()
	if !hasOutcome || jobID != "job-1" || update.Status != "SUCCEEDED" || update.StatusDetails["version"] != "0.2.0" {
		t.Fatalf("unexpected outcome %s %+v", jobID, update)
	}
	if err := guard.OutcomeReported(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Error("state must be removed")
	}
}

func TestGuardRestoresThePreviousBinaryAfterTooManyStarts(t *testing.T) {
	directory, binaryPath := installedBinary(t, "new", "old")
	statePath := filepath.Join(directory, "update-state.json")
	_ = writeUpdateState(statePath, UpdateState{JobID: "job-1", Version: "0.2.0", Attempts: 3})
	guard := &Guard{StatePath: statePath, BinaryPath: binaryPath}

	if err := guard.Start("0.2.0", func(error) {}); !errors.Is(err, ErrRolledBack) {
		t.Fatalf("expected a rollback, got %v", err)
	}
	if testkit.ReadString(t, binaryPath) != "old" {
		t.Error("previous binary not restored")
	}
	state, _ := readUpdateState(statePath)
	if !state.RolledBack || !strings.Contains(state.Reason, "started 3 times") {
		t.Errorf("unexpected state %+v", state)
	}

	// The restored binary reports FAILED with that reason.
	previous := &Guard{StatePath: statePath, BinaryPath: binaryPath}
	if err := previous.Start("0.1.0", func(error) {}); err != nil {
		t.Fatal(err)
	}
	if _, update, _ := previous.PendingOutcome(); update.Status != "FAILED" || !strings.Contains(update.StatusDetails["reason"], "started 3 times") {
		t.Errorf("unexpected outcome %+v", update)
	}
}

func TestGuardRestoresThePreviousBinaryWhenTheNewOneDoesNotConnectInTime(t *testing.T) {
	directory, binaryPath := installedBinary(t, "new", "old")
	statePath := filepath.Join(directory, "update-state.json")
	_ = writeUpdateState(statePath, UpdateState{JobID: "job-1", Version: "0.2.0"})
	deadline := make(chan error, 1)
	guard := &Guard{StatePath: statePath, BinaryPath: binaryPath, connectBy: 20 * time.Millisecond}

	if err := guard.Start("0.2.0", func(err error) { deadline <- err }); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-deadline:
		if !errors.Is(err, ErrRolledBack) {
			t.Fatalf("expected a rollback, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("deadline never fired")
	}
	if testkit.ReadString(t, binaryPath) != "old" {
		t.Error("previous binary not restored")
	}
	if _, _, hasOutcome := guard.PendingOutcome(); hasOutcome {
		t.Error("a connection after the deadline must not report SUCCEEDED")
	}
	if state, _ := readUpdateState(statePath); !state.RolledBack || !strings.Contains(state.Reason, "did not connect") {
		t.Errorf("unexpected state %+v", state)
	}
}

// says is what the downloaded program answers when it is tried.
func installerFor(t *testing.T, serverClient *http.Client, signer releaseSigner, says string) (*Installer, string) {
	t.Helper()
	directory, binaryPath := installedBinary(t, "running", "")
	runner := &testkit.RecordingRunner{Outputs: map[string]string{}}
	installer := &Installer{
		ServiceName: "demo-box",
		KeyPath:     filepath.Join(directory, "release.pub.pem"),
		DownloadDir: t.TempDir(),
		Guard:       &Guard{StatePath: filepath.Join(directory, "update-state.json"), BinaryPath: binaryPath},
		Client:      serverClient,
		Runner:      runner,
		Logger:      slog.New(slog.DiscardHandler),
	}
	signer.writePublicKey(t, installer.KeyPath)
	runner.Outputs[filepath.Join(installer.DownloadDir, "demo-box.download")+" -version"] = says
	return installer, binaryPath
}

func TestUpdateAgentVerifiesSwapsAndRestarts(t *testing.T) {
	artifact := []byte("agent 0.2.0 binary")
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { _, _ = writer.Write(artifact) }))
	defer server.Close()
	signer := newReleaseSigner(t)
	sha256Hex, signature := signer.sign(t, artifact)
	installer, binaryPath := installerFor(t, server.Client(), signer, "demo-box 0.2.0")

	outcome := installer.Install(context.Background(), "job-7", job.Document{Operation: job.OperationUpdateAgent, Version: "0.2.0", URL: server.URL + "/agent", SHA256: sha256Hex, Signature: signature})

	if outcome.Update.Status != "IN_PROGRESS" || outcome.ExitCode != 0 {
		t.Fatalf("unexpected outcome %+v", outcome)
	}
	if testkit.ReadString(t, binaryPath) != string(artifact) || testkit.ReadString(t, binaryPath+".prev") != "running" {
		t.Error("binary not swapped with the previous one kept")
	}
	if info, _ := os.Stat(binaryPath); info.Mode().Perm() != 0o755 {
		t.Errorf("binary mode %v", info.Mode())
	}
	if state, _ := readUpdateState(installer.Guard.StatePath); state == nil || state.JobID != "job-7" || state.Version != "0.2.0" || state.Attempts != 0 {
		t.Errorf("unexpected update state %+v", state)
	}
}

func TestUpdateAgentRefusesATamperedOrOversizedRelease(t *testing.T) {
	artifact := []byte("agent 0.2.0 binary")
	signer := newReleaseSigner(t)
	sha256Hex, signature := signer.sign(t, artifact)
	_, impostorSignature := newReleaseSigner(t).sign(t, artifact)

	cases := []struct {
		name      string
		served    []byte
		signature string
		says      string
		wantError string
	}{
		{"tampered bytes", []byte("agent 0.2.0 binarX"), signature, "demo-box 0.2.0", "sha256"},
		{"signed by someone else", artifact, impostorSignature, "demo-box 0.2.0", "signature"},
		{"over 32 MB", make([]byte, MaxReleaseBytes+1), signature, "demo-box 0.2.0", "limit"},
		{"another version than announced", artifact, signature, "demo-box 0.1.9", "0.1.9"},
		{"another product's program", artifact, signature, "other-box 0.2.0", "other-box"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { _, _ = writer.Write(testCase.served) }))
			defer server.Close()
			installer, binaryPath := installerFor(t, server.Client(), signer, testCase.says)

			outcome := installer.Install(context.Background(), "job-8", job.Document{Operation: job.OperationUpdateAgent, Version: "0.2.0", URL: server.URL, SHA256: sha256Hex, Signature: testCase.signature})

			if outcome.Update.Status != "FAILED" || !strings.Contains(outcome.Update.StatusDetails["reason"], testCase.wantError) || outcome.ExitCode != -1 {
				t.Fatalf("unexpected outcome %+v", outcome)
			}
			if testkit.ReadString(t, binaryPath) != "running" {
				t.Error("the running binary must be untouched")
			}
			if _, err := os.Stat(installer.Guard.StatePath); !errors.Is(err, os.ErrNotExist) {
				t.Error("no update state may be left behind")
			}
			if leftovers, _ := filepath.Glob(filepath.Join(installer.DownloadDir, "*")); len(leftovers) != 0 {
				t.Errorf("download left behind: %v", leftovers)
			}
		})
	}
}

func TestUpdateAgentToTheRunningVersionSucceedsWithoutDownloading(t *testing.T) {
	installer, _ := installerFor(t, http.DefaultClient, newReleaseSigner(t), "")
	outcome := installer.Install(context.Background(), "job-9", job.Document{Operation: job.OperationUpdateAgent, Version: version.Agent, URL: "https://unreachable.invalid/x"})
	if outcome.Update.Status != "SUCCEEDED" || outcome.Update.StatusDetails["version"] != version.Agent {
		t.Fatalf("unexpected outcome %+v", outcome)
	}
}
