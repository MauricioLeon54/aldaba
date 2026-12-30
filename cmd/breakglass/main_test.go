package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const secretToken = "AQGAAXsecret-source-token"

var testNow = time.Date(2026, 10, 1, 20, 0, 0, 0, time.UTC)

func testConsole() (console, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	return console{stdin: strings.NewReader(""), stdout: &stdout, stderr: &stderr, stdinFd: -1, stdoutFd: -1}, &stdout, &stderr
}

func runForTest(args ...string) (int, string) {
	terminal, stdout, stderr := testConsole()
	code := run(args, terminal, func() time.Time { return testNow })
	return code, stdout.String() + stderr.String()
}

func newEd25519(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return private
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	signer, err := ssh.NewSignerFromKey(newEd25519(t))
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func validSessionFile(t *testing.T, private ed25519.PrivateKey) sessionFile {
	t.Helper()
	file := sessionFile{Format: 1, Serial: "0200c0ffee01", Region: "us-east-1", ExpiresAt: "2026-10-01T20:35:00Z", SourceAccessToken: secretToken}
	if private != nil {
		der, err := x509.MarshalPKCS8PrivateKey(private)
		if err != nil {
			t.Fatal(err)
		}
		file.PrivateKeyPkcs8 = base64.StdEncoding.EncodeToString(der)
	}
	return file
}

func writeJSON(t *testing.T, value any) string {
	t.Helper()
	contents, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return writeFile(t, contents)
}

func writeFile(t *testing.T, contents []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "acme-0200c0ffee01-202610012005.breakglass")
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func noWarnings(t *testing.T) func(string) {
	return func(message string) { t.Errorf("unexpected warning %q", message) }
}

func TestFlagFormRefusesAnythingButLoopbackAndNeverPrintsTheToken(t *testing.T) {
	cases := []struct {
		args      []string
		wantError string
	}{
		{[]string{"-token", secretToken, "-listen", "0.0.0.0:2222"}, "loopback"},
		{[]string{"-token", secretToken, "-listen", ":2222"}, "loopback"},
		{[]string{"-token", secretToken, "-listen", "192.168.1.20:2222"}, "loopback"},
		{[]string{"-token", secretToken, "-region", "us-east-1.evil.example"}, "region"},
		{[]string{}, "-token or a session file is required"},
		{[]string{"-token", secretToken, "-serial", "0200C0FFEE01"}, "12 lowercase hex"},
		{[]string{"-token", secretToken, "-serial", "0200c0ffee01;rm"}, "12 lowercase hex"},
		{[]string{"-token", secretToken, "-key", "id_ed25519"}, "-key needs -serial"},
		{[]string{"-token", secretToken, "-key", filepath.Join(t.TempDir(), "missing"), "-serial", "0200c0ffee01"}, "cannot read"},
		{[]string{"-token", secretToken, "-expires", "in 30 minutes"}, "RFC 3339"},
		{[]string{"-token", secretToken, "-expires", "2026-10-01T19:59:00Z"}, "expired"},
		{[]string{"a.breakglass", "b.breakglass"}, "one session file"},
	}
	for _, testCase := range cases {
		code, output := runForTest(testCase.args...)
		if code != 2 {
			t.Errorf("%q: exit %d", testCase.args, code)
		}
		if !strings.Contains(output, testCase.wantError) {
			t.Errorf("%q: output %q", testCase.args, output)
		}
		if strings.Contains(output, secretToken) {
			t.Errorf("%q: the token was printed", testCase.args)
		}
	}
}

func TestVersionIsPrinted(t *testing.T) {
	if code, output := runForTest("-version"); code != 0 || output != "breakglass dev\n" {
		t.Errorf("exit %d, output %q", code, output)
	}
}

func TestHeaderShowsWhatIsKnown(t *testing.T) {
	if header := buildHeader("", time.Time{}); header != "ALDABA · emergency access" {
		t.Errorf("header %q", header)
	}
	expiresAt := time.Date(2026, 10, 1, 20, 35, 0, 0, time.UTC)
	header := buildHeader("0200c0ffee01", expiresAt)
	if !strings.HasPrefix(header, "ALDABA · emergency access · box 0200c0ffee01 · ends ") || !strings.HasSuffix(header, "(20:35 UTC)") {
		t.Errorf("header %q", header)
	}
}

func TestSessionFileIsReadThenDeleted(t *testing.T) {
	private := newEd25519(t)
	path := writeJSON(t, validSessionFile(t, private))
	opened, err := readSessionFile(path, testNow, false, noWarnings(t))
	if err != nil {
		t.Fatal(err)
	}
	if exists(path) {
		t.Error("the session file was not deleted")
	}
	wantPublic, _ := ssh.NewPublicKey(private.Public())
	if opened.serial != "0200c0ffee01" || opened.region != "us-east-1" || opened.token != secretToken || opened.signer == nil ||
		!bytes.Equal(opened.signer.PublicKey().Marshal(), wantPublic.Marshal()) || !opened.expiresAt.Equal(time.Date(2026, 10, 1, 20, 35, 0, 0, time.UTC)) {
		t.Errorf("opened %+v", opened)
	}
}

func TestAnInvalidSessionFileIsRefusedAndStillDeleted(t *testing.T) {
	cases := []struct {
		name      string
		mutate    func(*sessionFile)
		wantError string
	}{
		{"serial", func(file *sessionFile) { file.Serial = "0200C0FFEE01" }, "serial"},
		{"region", func(file *sessionFile) { file.Region = "us-east-1.evil.example" }, "region"},
		{"expiry format", func(file *sessionFile) { file.ExpiresAt = "tomorrow" }, "RFC 3339"},
		{"expired", func(file *sessionFile) { file.ExpiresAt = "2026-10-01T20:00:00Z" }, "expired"},
		{"no token", func(file *sessionFile) { file.SourceAccessToken = "" }, "sourceAccessToken"},
		{"long token", func(file *sessionFile) { file.SourceAccessToken = strings.Repeat("A", 3*1024+1) }, "sourceAccessToken"},
		{"key not base64", func(file *sessionFile) { file.PrivateKeyPkcs8 = "%%%" }, "base64"},
		{"key not pkcs8", func(file *sessionFile) { file.PrivateKeyPkcs8 = base64.StdEncoding.EncodeToString([]byte(secretToken)) }, "PKCS #8"},
	}
	for _, testCase := range cases {
		file := validSessionFile(t, newEd25519(t))
		testCase.mutate(&file)
		path := writeJSON(t, file)
		_, err := readSessionFile(path, testNow, false, noWarnings(t))
		if err == nil || !strings.Contains(err.Error(), testCase.wantError) || strings.Contains(err.Error(), secretToken) {
			t.Errorf("%s: error %v", testCase.name, err)
		}
		if exists(path) {
			t.Errorf("%s: the session file was not deleted", testCase.name)
		}
	}
}

func TestAFileThatIsNotASessionFileIsLeftAlone(t *testing.T) {
	for name, contents := range map[string][]byte{
		"not json":     []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n"),
		"other format": []byte(`{"format":2,"sourceAccessToken":"x"}`),
		"too large":    bytes.Repeat([]byte(" "), 16*1024+1),
	} {
		path := writeFile(t, contents)
		if _, err := readSessionFile(path, testNow, false, noWarnings(t)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
		if !exists(path) {
			t.Errorf("%s: the file was deleted", name)
		}
	}
}

func TestAnOwnKeySessionNeedsKeyAndKeepsTheFileUntilGivenOne(t *testing.T) {
	path := writeJSON(t, validSessionFile(t, nil))
	code, output := runForTest(path)
	if code != 2 || !strings.Contains(output, "-key") || strings.Contains(output, secretToken) {
		t.Errorf("exit %d, output %q", code, output)
	}
	if !exists(path) {
		t.Fatal("the file was deleted although it could not be used")
	}
	opened, err := readSessionFile(path, testNow, true, noWarnings(t))
	if err != nil || opened.signer != nil || exists(path) {
		t.Errorf("with -key: %+v %v, kept %v", opened, err, exists(path))
	}
}

func TestRunRefusesAnExpiredSessionFileWithoutPrintingIt(t *testing.T) {
	t.Run("the tool refuses an expired session file (TC-HU29-87)", func(t *testing.T) {
		file := validSessionFile(t, newEd25519(t))
		file.ExpiresAt = "2026-10-01T19:00:00Z"
		path := writeJSON(t, file)
		code, output := runForTest(path)
		if code != 2 || !strings.Contains(output, "expired") || strings.Contains(output, secretToken) || strings.Contains(output, file.PrivateKeyPkcs8) {
			t.Errorf("exit %d, output %q", code, output)
		}
		if exists(path) {
			t.Error("the expired session file was left on disk")
		}
	})
	if code, output := runForTest("-token", secretToken, writeJSON(t, validSessionFile(t, nil))); code != 2 || !strings.Contains(output, "only -key") {
		t.Errorf("file plus -token: exit %d, output %q", code, output)
	}
}

func TestLoadKeyFileAsksForThePassphraseOnlyWhenNeeded(t *testing.T) {
	private := newEd25519(t)
	plain, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte("correct horse"))
	if err != nil {
		t.Fatal(err)
	}
	never := func() ([]byte, error) { t.Error("asked for a passphrase"); return nil, errors.New("no") }
	if _, err := loadKeyFile(writeFile(t, pem.EncodeToMemory(plain)), never); err != nil {
		t.Errorf("plain key: %v", err)
	}
	encryptedPath := writeFile(t, pem.EncodeToMemory(encrypted))
	if _, err := loadKeyFile(encryptedPath, func() ([]byte, error) { return []byte("correct horse"), nil }); err != nil {
		t.Errorf("encrypted key: %v", err)
	}
	if _, err := loadKeyFile(encryptedPath, func() ([]byte, error) { return []byte("wrong"), nil }); err == nil {
		t.Error("a wrong passphrase was accepted")
	}
}

// serveOneShell is the box's dropbear: it accepts root with authorized, answers a shell request
// with "hello" and exit status 3.
func serveOneShell(conn net.Conn, hostKey ssh.Signer, authorized ssh.PublicKey) {
	config := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if meta.User() == "root" && bytes.Equal(key.Marshal(), authorized.Marshal()) {
			return nil, nil
		}
		return nil, errors.New("denied")
	}}
	config.AddHostKey(hostKey)
	serverConn, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	defer serverConn.Close()
	go ssh.DiscardRequests(requests)
	for newChannel := range channels {
		channel, channelRequests, err := newChannel.Accept()
		if err != nil {
			return
		}
		for request := range channelRequests {
			if request.Type != "shell" {
				_ = request.Reply(false, nil)
				continue
			}
			_ = request.Reply(true, nil)
			_, _ = channel.Write([]byte("hello\n"))
			_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{3}))
			_ = channel.Close()
			return
		}
	}
}

// connectedPair is a loopback TCP pair. A bare net.Pipe between two SSH ends deadlocks: both write
// their version line first and an unbuffered pipe has nowhere to put it.
func connectedPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	return client, server
}

func shellAgainst(t *testing.T, hostKey ssh.Signer, client ssh.Signer, knownHostsPath string) (int, string, error) {
	t.Helper()
	// As in the tool: the client speaks over an in-memory pipe whose other end a relay drains
	// both ways (here into a TCP connection to the box).
	clientEnd, relayEnd := net.Pipe()
	boxSide, serverEnd := connectedPair(t)
	go func() { _, _ = io.Copy(boxSide, relayEnd); _ = boxSide.Close() }()
	go func() { _, _ = io.Copy(relayEnd, boxSide); _ = relayEnd.Close() }()
	go serveOneShell(serverEnd, hostKey, client.PublicKey())
	terminal, stdout, stderr := testConsole()
	code, err := runShell(clientEnd, client, "0200c0ffee01", knownHostsPath, terminal)
	return code, stdout.String() + stderr.String(), err
}

func TestShellPinsTheHostKeyPerSerialAndRefusesAChange(t *testing.T) {
	knownHostsPath := filepath.Join(t.TempDir(), ".aldaba", "known_hosts")
	hostKey, client := newSigner(t), newSigner(t)

	code, output, err := shellAgainst(t, hostKey, client, knownHostsPath)
	if err != nil || code != 3 || !strings.Contains(output, "hello") || !strings.Contains(output, ssh.FingerprintSHA256(hostKey.PublicKey())) {
		t.Fatalf("first use: exit %d, output %q, %v", code, output, err)
	}
	if info, err := os.Stat(filepath.Dir(knownHostsPath)); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("~/.aldaba: %v %v", info, err)
	}
	recorded, _ := os.ReadFile(knownHostsPath)
	if want := "aldaba-box-0200c0ffee01 " + string(ssh.MarshalAuthorizedKey(hostKey.PublicKey())); string(recorded) != want {
		t.Errorf("known_hosts %q, want %q", recorded, want)
	}

	if code, output, err := shellAgainst(t, hostKey, client, knownHostsPath); err != nil || code != 3 || strings.Contains(output, "pinned") {
		t.Errorf("same key: exit %d, output %q, %v", code, output, err)
	}

	_, _, err = shellAgainst(t, newSigner(t), client, knownHostsPath)
	if err == nil || !strings.Contains(err.Error(), "BOX 0200c0ffee01 CHANGED") {
		t.Errorf("changed key: %v", err)
	}
	if after, _ := os.ReadFile(knownHostsPath); !bytes.Equal(after, recorded) {
		t.Error("a refused key changed known_hosts")
	}
}

func TestShellIsRefusedWithAKeyTheBoxDoesNotAuthorize(t *testing.T) {
	clientEnd, serverEnd := connectedPair(t)
	go serveOneShell(serverEnd, newSigner(t), newSigner(t).PublicKey())
	terminal, _, _ := testConsole()
	if _, err := runShell(clientEnd, newSigner(t), "0200c0ffee01", filepath.Join(t.TempDir(), "known_hosts"), terminal); err == nil {
		t.Fatal("expected the login to be refused")
	}
}
