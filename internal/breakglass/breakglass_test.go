package breakglass

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/MauricioLeon54/aldaba/internal/job"
	"github.com/MauricioLeon54/aldaba/internal/tunnel"
	"github.com/MauricioLeon54/aldaba/profile"
)

const testTunnelToken = "AQGAAXiVzSmRL1VaJ22G7eRb-test-token"

func sshString(value []byte) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(value))), value...)
}

func testEd25519Key(t *testing.T) string {
	t.Helper()
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	blob := append(sshString([]byte("ssh-ed25519")), sshString(publicKey)...)
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob)
}

func testEcdsaKey(t *testing.T) string {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	point, err := privateKey.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	blob := append(append(sshString([]byte("ecdsa-sha2-nistp256")), sshString([]byte("nistp256"))...), sshString(point)...)
	return "ecdsa-sha2-nistp256 " + base64.StdEncoding.EncodeToString(blob)
}

func TestValidateOpenBreakGlass(t *testing.T) {
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	edKey, ecKey := testEd25519Key(t), testEcdsaKey(t)
	in := func(duration time.Duration) string { return now.Add(duration).Format(time.RFC3339) }
	rsaBlob := base64.StdEncoding.EncodeToString(append(sshString([]byte("ssh-rsa")), make([]byte, 40)...))
	mislabeled := "ecdsa-sha2-nistp256 " + strings.Fields(edKey)[1]

	cases := []struct {
		name      string
		document  job.Document
		wantKey   string
		wantError string
	}{
		{"ed25519 with a comment", job.Document{TunnelID: "tunnel-1", PublicKey: edKey + " mau@laptop", ExpiresAt: in(30 * time.Minute)}, edKey, ""},
		{"ecdsa at exactly 60 min", job.Document{TunnelID: "tunnel-1", PublicKey: ecKey, ExpiresAt: in(60 * time.Minute)}, ecKey, ""},
		{"expired", job.Document{TunnelID: "tunnel-1", PublicKey: edKey, ExpiresAt: in(-time.Second)}, "", "in the past"},
		{"more than an hour", job.Document{TunnelID: "tunnel-1", PublicKey: edKey, ExpiresAt: in(61 * time.Minute)}, "", "more than 1h0m0s ahead"},
		{"no expiry", job.Document{TunnelID: "tunnel-1", PublicKey: edKey}, "", "expiresAt"},
		{"no tunnel", job.Document{PublicKey: edKey, ExpiresAt: in(time.Minute)}, "", "tunnelId"},
		{"options prefix", job.Document{TunnelID: "t", PublicKey: `command="sh" ` + edKey, ExpiresAt: in(time.Minute)}, "", "without options"},
		{"two lines", job.Document{TunnelID: "t", PublicKey: edKey + "\n" + ecKey, ExpiresAt: in(time.Minute)}, "", "one line"},
		{"rsa", job.Document{TunnelID: "t", PublicKey: "ssh-rsa " + rsaBlob, ExpiresAt: in(time.Minute)}, "", "without options"},
		{"type does not match the blob", job.Document{TunnelID: "t", PublicKey: mislabeled, ExpiresAt: in(time.Minute)}, "", "not a valid"},
		{"not base64", job.Document{TunnelID: "t", PublicKey: "ssh-ed25519 !!!", ExpiresAt: in(time.Minute)}, "", "not a valid"},
		{"too long", job.Document{TunnelID: "t", PublicKey: edKey + " " + strings.Repeat("x", 1024), ExpiresAt: in(time.Minute)}, "", "1 to 1024"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			request, err := validateOpen(testCase.document, now)
			if testCase.wantError == "" {
				if err != nil || request.publicKey != testCase.wantKey {
					t.Fatalf("key %q, error %v", request.publicKey, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), testCase.wantError) {
				t.Fatalf("expected an error mentioning %q, got %v", testCase.wantError, err)
			}
		})
	}
}

func TestParseTunnelNotify(t *testing.T) {
	now := time.Now()
	notify, err := parseTunnelNotify([]byte(`{"clientAccessToken":"`+testTunnelToken+`","clientMode":"destination","region":"us-east-1","services":["SSH"]}`), now)
	if err != nil || string(notify.token) != testTunnelToken || notify.region != "us-east-1" {
		t.Fatalf("%+v %v", notify, err)
	}
	for _, payload := range []string{
		`{"clientAccessToken":"` + testTunnelToken + `","clientMode":"source","region":"us-east-1","services":["SSH"]}`,
		`{"clientAccessToken":"` + testTunnelToken + `","clientMode":"destination","region":"us-east-1.evil.example/x","services":["SSH"]}`,
		`{"clientAccessToken":"` + testTunnelToken + `","clientMode":"destination","region":"us-east-1","services":["VNC"]}`,
		`{"clientMode":"destination","region":"us-east-1","services":["SSH"]}`,
		`not json ` + testTunnelToken,
	} {
		_, err := parseTunnelNotify([]byte(payload), now)
		if err == nil || strings.Contains(err.Error(), testTunnelToken) {
			t.Errorf("%s: expected an error without the token, got %v", payload, err)
		}
	}
}

func TestAccessTokenNeverPrints(t *testing.T) {
	token := accessToken(testTunnelToken)
	for _, printed := range []string{token.String(), token.GoString(), token.LogValue().String()} {
		if strings.Contains(printed, testTunnelToken) {
			t.Fatalf("token printed: %s", printed)
		}
	}
}

func TestDropbearListensOnLoopbackOnly(t *testing.T) {
	hostKeyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(hostKeyDir, "dropbear_ed25519_host_key"), []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	args, err := buildDropbearArgs(breakGlassListenAddress, hostKeyDir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-F", "-E", "-s", "-g", "-j", "-k", "-p", "127.0.0.1:2222", "-r", filepath.Join(hostKeyDir, "dropbear_ed25519_host_key")}
	if !slices.Equal(args, want) {
		t.Fatalf("argv %q, want %q", args, want)
	}
	if slices.Contains(args, "-a") {
		t.Fatal("dropbear must not allow gateway ports")
	}

	if args, _ := buildDropbearArgs(breakGlassListenAddress, t.TempDir()); args[len(args)-1] != "-R" {
		t.Fatalf("without host keys dropbear must generate them: %q", args)
	}
	for _, listen := range []string{"0.0.0.0:2222", ":2222", "192.168.1.50:2222", "[::]:2222", "localhost:2222", "2222"} {
		if _, err := buildDropbearArgs(listen, hostKeyDir); err == nil {
			t.Errorf("%q: expected a refusal", listen)
		}
	}
}

func testPaths(t *testing.T) Paths {
	root := t.TempDir()
	paths := Paths{
		RunDir:         filepath.Join(root, "run", "aldaba-breakglass"),
		authorizedKeys: filepath.Join(root, "dropbear", "authorized_keys"),
		hostKeyDir:     filepath.Join(root, "dropbear"),
		procRoot:       filepath.Join(root, "proc"),
	}
	if err := os.MkdirAll(paths.hostKeyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestSessionKeyIsInstalledAndRemovedWithoutTrace(t *testing.T) {
	paths := testPaths(t)
	sessionKey := testEd25519Key(t)

	// A field box: no key file before, none after.
	if err := installSessionKey(paths, sessionKey); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(paths.authorizedKeys); err != nil || target != paths.sessionKeys() {
		t.Fatalf("authorized_keys is not the session symlink: %q %v", target, err)
	}
	info, err := os.Stat(paths.sessionKeys())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("session key file %v %v", info, err)
	}
	if err := removeSessionKey(paths); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{paths.authorizedKeys, paths.RunDir, paths.savedKeys()} {
		if _, err := os.Lstat(path); err == nil {
			t.Errorf("%s left behind", path)
		}
	}

	// The bench kit: its own key keeps working during the session and is restored after it.
	benchKey := testEcdsaKey(t) + " bench"
	if err := os.WriteFile(paths.authorizedKeys, []byte(benchKey), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installSessionKey(paths, sessionKey); err != nil {
		t.Fatal(err)
	}
	during, _ := os.ReadFile(paths.authorizedKeys)
	if string(during) != benchKey+"\n"+sessionKey+"\n" {
		t.Fatalf("during the session: %q", during)
	}
	// A crashed agent's leftovers are what the next start cleans.
	glass, _, _ := testGlass(t, "")
	glass.Paths = paths
	glass.CleanStale()
	after, err := os.ReadFile(paths.authorizedKeys)
	if err != nil || string(after) != benchKey {
		t.Fatalf("bench key not restored: %q %v", after, err)
	}
	if _, err := os.Lstat(paths.RunDir); err == nil {
		t.Fatal("session directory left behind")
	}
}

func TestCleanStaleKillsOnlyTheSessionDropbear(t *testing.T) {
	paths := testPaths(t)
	writeProcess := func(pid string, commandLine string) {
		if err := os.MkdirAll(filepath.Join(paths.procRoot, pid), 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(paths.procRoot, pid, "cmdline"), []byte(commandLine), 0o600)
	}
	writeProcess("321", "/usr/sbin/dropbear\x00-F\x00-p\x00127.0.0.1:2222\x00")
	writeProcess("654", "/usr/sbin/uhttpd\x00-p\x00127.0.0.1:2222\x00")

	for pid, wantKilled := range map[string]bool{"321": true, "654": false, "999": false} {
		_ = os.MkdirAll(paths.RunDir, 0o700)
		_ = os.WriteFile(paths.pidFile(), []byte(pid), 0o600)
		var killed []int
		glass, _, _ := testGlass(t, "")
		glass.Paths = paths
		glass.listen = breakGlassListenAddress
		glass.kill = func(pid int) error { killed = append(killed, pid); return nil }
		glass.CleanStale()
		if (len(killed) == 1) != wantKilled {
			t.Errorf("pid %s: killed %v", pid, killed)
		}
		if _, err := os.Lstat(paths.RunDir); err == nil {
			t.Errorf("pid %s: session directory left behind", pid)
		}
	}
}

// fakeTunnelService accepts destination connections that carry testTunnelToken and hands each to
// the test.
func fakeTunnelService(t *testing.T) (string, chan *websocket.Conn) {
	t.Helper()
	connections := make(chan *websocket.Conn, 4)
	upgrader := websocket.Upgrader{Subprotocols: []string{tunnel.Subprotocol}}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("access-token") != testTunnelToken || request.URL.Query().Get("local-proxy-mode") != "destination" {
			http.Error(writer, "forbidden", http.StatusForbidden)
			return
		}
		ws, err := upgrader.Upgrade(writer, request, nil)
		if err != nil {
			return
		}
		connections <- ws
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/tunnel?local-proxy-mode=destination", connections
}

func sendTunnelMessage(t *testing.T, ws *websocket.Conn, message tunnel.Message) {
	t.Helper()
	encoded := message.Marshal()
	if err := ws.WriteMessage(websocket.BinaryMessage, append(binary.BigEndian.AppendUint16(nil, uint16(len(encoded))), encoded...)); err != nil {
		t.Fatal(err)
	}
}

// receiveTunnelMessage reads one message; the agent sends each in its own frame.
func receiveTunnelMessage(ws *websocket.Conn) (tunnel.Message, error) {
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, frame, err := ws.ReadMessage()
	if err != nil {
		return tunnel.Message{}, err
	}
	return tunnel.Unmarshal(frame[2:])
}

func freeLoopbackAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

// recorder keeps the job statuses a session reports, in place of the agent.
type recorder struct {
	mu      sync.Mutex
	updates map[string][]job.Update
}

func (recorder *recorder) report(_ context.Context, jobID string, update job.Update) error {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.updates[jobID] = append(recorder.updates[jobID], update)
	return nil
}

func (recorder *recorder) last(jobID string) job.Update {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if updates := recorder.updates[jobID]; len(updates) > 0 {
		return updates[len(updates)-1]
	}
	return job.Update{}
}

// awaitStatus polls until the job's last update has status.
func (recorder *recorder) awaitStatus(t *testing.T, jobID string, status string) job.Update {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if update := recorder.last(jobID); update.Status == status {
			return update
		}
	}
	t.Fatalf("job %s never reached %s: %+v", jobID, status, recorder.last(jobID))
	return job.Update{}
}

func testGlass(t *testing.T, endpoint string) (*Manager, *recorder, *fakeStarter) {
	t.Helper()
	reports := &recorder{updates: map[string][]job.Update{}}
	starter := &fakeStarter{listen: freeLoopbackAddress(t)}
	glass := New(profile.Profile{ID: "demo", DisplayName: "Demo Box"}, "0200c0ffee01", "0.2.8", slog.New(slog.DiscardHandler), reports.report)
	glass.Paths = testPaths(t)
	glass.listen = starter.listen
	glass.starter = starter
	glass.endpoint = func(string) (string, error) { return endpoint, nil }
	t.Cleanup(glass.Wait)
	return glass, reports, starter
}

func notifyPayload() []byte {
	return []byte(`{"clientAccessToken":"` + testTunnelToken + `","clientMode":"destination","region":"us-east-1","services":["SSH"]}`)
}

// openSession runs one openBreakGlass job and returns what it answered at once.
func openSession(t *testing.T, ctx context.Context, glass *Manager, jobID string, expiresIn time.Duration) job.Outcome {
	t.Helper()
	return glass.Open(ctx, job.Execution{JobID: jobID}, job.Document{TunnelID: "tunnel-1", PublicKey: testEd25519Key(t), ExpiresAt: time.Now().Add(expiresIn).UTC().Format(time.RFC3339Nano)})
}

func awaitTeardown(t *testing.T, glass *Manager, starter *fakeStarter) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		glass.mu.Lock()
		isOpen := glass.cancel != nil
		glass.mu.Unlock()
		if !isOpen {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if daemon := starter.lastDaemon(); daemon != nil && !daemon.isStopped() {
		t.Error("dropbear still running after the session")
	}
	paths := glass.Paths
	for _, path := range []string{paths.authorizedKeys, paths.RunDir} {
		if _, err := os.Lstat(path); err == nil {
			t.Errorf("%s left behind after the session", path)
		}
	}
}

func TestBreakGlassSessionOpensRelaysAndCloses(t *testing.T) {
	endpoint, connections := fakeTunnelService(t)
	glass, reports, starter := testGlass(t, endpoint)
	ctx := context.Background()

	// The token arrives first (the server opens the tunnel before it creates the job).
	glass.HandleNotify(notifyPayload())
	openSession(t, ctx, glass, "open-1", 30*time.Minute)

	update := reports.awaitStatus(t, "open-1", job.Succeeded)
	if update.StatusDetails["tunnelId"] != "tunnel-1" {
		t.Errorf("statusDetails %v", update.StatusDetails)
	}
	var ws *websocket.Conn
	select {
	case ws = <-connections:
	case <-time.After(5 * time.Second):
		t.Fatal("the agent never connected the tunnel")
	}
	if argv := starter.argv[0]; argv[0] != "dropbear" || !slices.Contains(argv, starter.listen) {
		t.Errorf("dropbear argv %q", argv)
	}
	if target, err := os.Readlink(glass.Paths.authorizedKeys); err != nil || target != glass.Paths.sessionKeys() {
		t.Errorf("session key not installed: %q %v", target, err)
	}
	if notice, err := os.ReadFile(glass.Paths.Motd()); err != nil || !strings.Contains(string(notice), "tunnel-1") ||
		!strings.Contains(string(notice), glass.serial) || strings.Contains(string(notice), testTunnelToken) {
		t.Errorf("session notice %q %v", notice, err)
	}

	// The tunnel relays to the loopback dropbear (the fake echoes).
	sendTunnelMessage(t, ws, tunnel.Message{Type: tunnel.TypeServiceIDs, AvailableServiceIDs: []string{"SSH"}})
	sendTunnelMessage(t, ws, tunnel.Message{Type: tunnel.TypeStreamStart, StreamID: 1, ServiceID: "SSH"})
	sendTunnelMessage(t, ws, tunnel.Message{Type: tunnel.TypeData, StreamID: 1, ServiceID: "SSH", Payload: []byte("SSH-2.0-test\r\n")})
	echoed, err := receiveTunnelMessage(ws)
	if err != nil || echoed.Type != tunnel.TypeData || string(echoed.Payload) != "SSH-2.0-test\r\n" || echoed.StreamID != 1 {
		t.Fatalf("echo %+v %v", echoed, err)
	}

	// One session at a time.
	glass.HandleNotify(notifyPayload())
	if outcome := openSession(t, ctx, glass, "open-2", 30*time.Minute); outcome.Update.StatusDetails["attempted"] != "false" {
		t.Errorf("second session: %v", outcome)
	}

	if closed := glass.Close().Update; closed.Status != job.Succeeded || closed.StatusDetails["wasOpen"] != "true" {
		t.Errorf("close: %v", closed)
	}
	awaitTeardown(t, glass, starter)
	if _, err := receiveTunnelMessage(ws); err == nil {
		t.Error("the tunnel is still open after closeBreakGlass")
	}
	if reported := fmt.Sprintf("%+v", reports.updates); strings.Contains(reported, testTunnelToken) {
		t.Fatalf("the tunnel token was reported: %s", reported)
	}
}

func TestBreakGlassTearsDownWhenTheTunnelCloses(t *testing.T) {
	endpoint, connections := fakeTunnelService(t)
	glass, reports, starter := testGlass(t, endpoint)
	ctx := context.Background()

	openSession(t, ctx, glass, "open-1", 30*time.Minute)
	// The token may also arrive after the job.
	glass.HandleNotify(notifyPayload())
	reports.awaitStatus(t, "open-1", job.Succeeded)
	ws := <-connections
	_ = ws.Close()
	awaitTeardown(t, glass, starter)
}

func TestBreakGlassTearsDownAtExpiry(t *testing.T) {
	t.Run("the box closes the tunnel and removes the key at expiresAt", func(t *testing.T) {
		endpoint, connections := fakeTunnelService(t)
		glass, reports, starter := testGlass(t, endpoint)
		ctx := context.Background()

		glass.HandleNotify(notifyPayload())
		openSession(t, ctx, glass, "open-1", 1500*time.Millisecond)
		reports.awaitStatus(t, "open-1", job.Succeeded)
		ws := <-connections
		awaitTeardown(t, glass, starter)
		if _, err := receiveTunnelMessage(ws); err == nil {
			t.Error("the tunnel is still open after expiresAt")
		}
	})
}

func TestBreakGlassTearsDownWhenTheAgentStops(t *testing.T) {
	endpoint, _ := fakeTunnelService(t)
	glass, reports, starter := testGlass(t, endpoint)
	ctx, stop := context.WithCancel(context.Background())

	glass.HandleNotify(notifyPayload())
	openSession(t, ctx, glass, "open-1", 30*time.Minute)
	reports.awaitStatus(t, "open-1", job.Succeeded)
	stop()
	glass.Wait()
	awaitTeardown(t, glass, starter)
}

func TestBreakGlassFailsWithoutATokenAndOnARefusedTunnel(t *testing.T) {
	endpoint, _ := fakeTunnelService(t)
	glass, reports, starter := testGlass(t, endpoint)
	ctx := context.Background()

	// No notify before expiry: FAILED, nothing installed, nothing started.
	openSession(t, ctx, glass, "open-1", time.Second)
	update := reports.awaitStatus(t, "open-1", job.Failed)
	if !strings.Contains(update.StatusDetails["reason"], "expired") {
		t.Errorf("reason %v", update.StatusDetails)
	}
	if len(starter.argv) != 0 {
		t.Error("dropbear started without a tunnel token")
	}

	// A token the service refuses: FAILED, and dropbear and the key are gone again.
	glass.HandleNotify([]byte(strings.Replace(string(notifyPayload()), testTunnelToken, "used-token", 1)))
	openSession(t, ctx, glass, "open-2", 30*time.Minute)
	update = reports.awaitStatus(t, "open-2", job.Failed)
	if !strings.Contains(update.StatusDetails["reason"], "403") {
		t.Errorf("reason %v", update.StatusDetails)
	}
	awaitTeardown(t, glass, starter)
}

func TestBreakGlassJobsThatMustNotOpen(t *testing.T) {
	glass, _, starter := testGlass(t, "ws://127.0.0.1:1/tunnel")
	ctx := context.Background()

	if outcome := openSession(t, ctx, glass, "open-1", -time.Minute); outcome.Update.StatusDetails["attempted"] != "false" {
		t.Errorf("expired: %v", outcome)
	}
	// Handed back IN_PROGRESS after a restart: the token died with the old process.
	if outcome := glass.Open(ctx, job.Execution{JobID: "open-2", StatusDetails: map[string]string{"stage": breakGlassOpeningStage}}, job.Document{}); outcome.Update.Status != job.Failed {
		t.Errorf("after restart: %v", outcome)
	}
	if closed := glass.Close().Update; closed.Status != job.Succeeded {
		t.Errorf("close with nothing open: %v", closed)
	}
	if len(starter.argv) != 0 {
		t.Error("dropbear started")
	}
}
