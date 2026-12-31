package printer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
)

// fakePrinter is a TCP printer. behave decides what it does with each connection; by default it
// takes everything until the box closes.
type fakePrinter struct {
	listener net.Listener
	mu       sync.Mutex
	tickets  []string
	open     int
	maxOpen  int
}

func startPrinter(t *testing.T, address string, behave func(connection *net.TCPConn)) *fakePrinter {
	t.Helper()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	printer := &fakePrinter{listener: listener}
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				if behave != nil {
					behave(connection.(*net.TCPConn))
					return
				}
				printer.mu.Lock()
				printer.open++
				printer.maxOpen = max(printer.maxOpen, printer.open)
				printer.mu.Unlock()
				ticket, _ := io.ReadAll(connection)
				printer.mu.Lock()
				defer printer.mu.Unlock()
				printer.open--
				if len(ticket) > 0 {
					printer.tickets = append(printer.tickets, string(ticket))
				}
			}()
		}
	}()
	return printer
}

func (printer *fakePrinter) printed() []string {
	printer.mu.Lock()
	defer printer.mu.Unlock()
	return append([]string(nil), printer.tickets...)
}

// awaitPrinted waits for the printer to note its tickets: the box knows a little earlier.
func (printer *fakePrinter) awaitPrinted(t *testing.T, want ...string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		got := printer.printed()
		if slices.Equal(got, want) {
			return
		}
		if time.Now().After(deadline) || len(got) > len(want) {
			t.Fatalf("%d tickets printed, want %d: %.200q", len(got), len(want), got)
		}
	}
}

func closedAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

// box is one run of the adapter over a directory; starting another over the same one is a restart.
type box struct {
	service *service
	stop    func()
	mu      sync.Mutex
	results []result
	offline bool
}

func startBox(t *testing.T, directory string, bootID string, addresses map[string]string) *box {
	t.Helper()
	box := newBox(t, directory, bootID, addresses)
	box.run(t)
	return box
}

func newBox(t *testing.T, directory string, bootID string, addresses map[string]string) *box {
	t.Helper()
	configured, index := []string{}, 1
	for id := range addresses {
		configured = append(configured, fmt.Sprintf(`{"id":%q,"host":"10.0.0.%d"}`, id, index))
		index++
	}
	created, err := configure(json.RawMessage(`{"printers":[`+strings.Join(configured, ",")+`]}`), adapter.Access{Logger: slog.New(slog.DiscardHandler), DataDir: directory})
	if err != nil {
		t.Fatal(err)
	}
	box := &box{service: created.(*service)}
	// Tests print on loopback, which the settings rightly refuse.
	for id, address := range addresses {
		box.service.printers[id].address = address
	}
	box.service.timing = timing{stall: 300 * time.Millisecond, firstBackoff: 10 * time.Millisecond, maxBackoff: 20 * time.Millisecond, eventRetry: 10 * time.Millisecond, stopGrace: 100 * time.Millisecond}
	box.service.boot = func() bootClock { return bootClock{bootID: bootID, uptime: time.Since(processStart)} }
	return box
}

func (box *box) run(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := box.service.Run(ctx, box.emit); err != nil {
			t.Error(err)
		}
	}()
	box.stop = sync.OnceFunc(func() { cancel(); <-done })
	t.Cleanup(box.stop)
}

func (box *box) emit(_ context.Context, eventID string, _ time.Time, payload any) error {
	box.mu.Lock()
	defer box.mu.Unlock()
	if box.offline {
		return errors.New("not connected")
	}
	if sent := payload.(result); eventID == "job-"+sent.JobID {
		box.results = append(box.results, sent)
	}
	return nil
}

func (box *box) setOffline(isOffline bool) {
	box.mu.Lock()
	defer box.mu.Unlock()
	box.offline = isOffline
}

func (box *box) print(t *testing.T, jobID string, printerID string, ttlSec int, data string) string {
	t.Helper()
	body, _ := json.Marshal(printBody{JobID: jobID, PrinterID: printerID, TTLSec: ttlSec, Data: []byte(data)})
	answer, err := box.service.Handle(t.Context(), adapter.Request{Operation: "print", Body: bytes.Replace(body, []byte(`,"url":"","sha256":""`), nil, 1)})
	if err != nil {
		t.Fatal(err)
	}
	return answer.(accepted).State
}

// awaitResults ignores the order: results of different printers have none.
func (box *box) awaitResults(t *testing.T, want ...string) []result {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		box.mu.Lock()
		results := append([]result(nil), box.results...)
		box.mu.Unlock()
		got := []string{}
		for _, reported := range results {
			got = append(got, reported.JobID+" "+reported.Result)
		}
		slices.Sort(got)
		slices.Sort(want)
		if slices.Equal(got, want) {
			return results
		}
		if time.Now().After(deadline) || len(got) > len(want) {
			t.Fatalf("results %v, want %v", got, want)
		}
	}
}

func bytesLeft(t *testing.T, directory string) []string {
	t.Helper()
	left, _ := filepath.Glob(filepath.Join(directory, "*.bin"))
	return left
}

func TestJobsPrintOnceInOrderOnOneConnectionAtATime(t *testing.T) {
	printer := startPrinter(t, "127.0.0.1:0", nil)
	directory := t.TempDir()
	box := startBox(t, directory, "boot-1", map[string]string{"kitchen": printer.listener.Addr().String()})
	var want, wantResults []string
	for index := range 20 {
		ticket := fmt.Sprintf("\x1b@ticket %d\n", index)
		want, wantResults = append(want, ticket), append(wantResults, fmt.Sprintf("j%d COMPLETED", index))
		box.print(t, fmt.Sprintf("j%d", index), "kitchen", 60, ticket)
		box.service.Check(t.Context())
	}
	box.awaitResults(t, wantResults...)

	if state := box.print(t, "j3", "kitchen", 60, "another ticket"); state != stateCompleted {
		t.Errorf("a job sent again must answer its state, got %s", state)
	}
	time.Sleep(50 * time.Millisecond)
	printer.awaitPrinted(t, want...)
	if printer.maxOpen != 1 {
		t.Errorf("%d connections at once: most printers take one", printer.maxOpen)
	}
	if left := bytesLeft(t, directory); len(left) != 0 {
		t.Errorf("tickets left on disk: %v", left)
	}
}

func TestAPrinterThatIsOffGetsItsJobsWhenItReturns(t *testing.T) {
	address := closedAddress(t)
	box := startBox(t, t.TempDir(), "boot-1", map[string]string{"kitchen": address})
	box.print(t, "short", "kitchen", 1, "too late")
	box.print(t, "first", "kitchen", 60, "one")
	box.print(t, "second", "kitchen", 60, "two")
	box.awaitResults(t, "short EXPIRED")
	if health := box.service.Check(t.Context()); health[0].Reachable {
		t.Error("the printer is off")
	}

	printer := startPrinter(t, address, nil)
	box.awaitResults(t, "short EXPIRED", "first COMPLETED", "second COMPLETED")
	printer.awaitPrinted(t, "one", "two")
}

func TestOnePrinterNeverDelaysAnother(t *testing.T) {
	bar := startPrinter(t, "127.0.0.1:0", nil)
	box := startBox(t, t.TempDir(), "boot-1", map[string]string{"kitchen": closedAddress(t), "bar": bar.listener.Addr().String()})
	box.print(t, "stuck", "kitchen", 60, "x")
	box.print(t, "fine", "bar", 60, "y")
	box.awaitResults(t, "fine COMPLETED")
}

func TestAnInterruptedJobIsUncertainAndNeverRepeated(t *testing.T) {
	long := strings.Repeat("x", maxJobBytes)
	cases := map[string]struct {
		behave func(connection *net.TCPConn)
		reason string
	}{
		"the printer runs out of paper": {func(connection *net.TCPConn) { _ = connection.SetReadBuffer(4096); time.Sleep(3 * time.Second) }, "stopped accepting"},
		"the connection breaks": {func(connection *net.TCPConn) {
			_, _ = io.ReadFull(connection, make([]byte, 100))
			_ = connection.SetLinger(0)
		}, "was lost"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			connections := 0
			printer := startPrinter(t, "127.0.0.1:0", func(connection *net.TCPConn) {
				mu.Lock()
				connections++
				mu.Unlock()
				testCase.behave(connection)
			})
			box := startBox(t, t.TempDir(), "boot-1", map[string]string{"kitchen": printer.listener.Addr().String()})
			box.print(t, "j1", "kitchen", 60, long)

			results := box.awaitResults(t, "j1 UNCERTAIN")
			time.Sleep(100 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			if connections != 1 || !strings.Contains(results[0].Reason, testCase.reason) {
				t.Errorf("%d connections, reason %q", connections, results[0].Reason)
			}
		})
	}
}

func TestARestartKeepsWaitingJobsAndNeverRepeatsOneInProgress(t *testing.T) {
	directory, address := t.TempDir(), closedAddress(t)
	first := startBox(t, directory, "boot-1", map[string]string{"kitchen": address, "gone": closedAddress(t)})
	first.print(t, "sending", "kitchen", 60, "half printed")
	first.print(t, "waiting", "kitchen", 60, "whole")
	first.print(t, "orphan", "gone", 60, "z")
	first.stop()
	// The program died after the first byte of "sending" may have left.
	if err := first.service.mark(first.service.store.jobs["sending"], stateSending); err != nil {
		t.Fatal(err)
	}

	printer := startPrinter(t, address, nil)
	second := startBox(t, directory, "boot-1", map[string]string{"kitchen": address})
	second.awaitResults(t, "sending UNCERTAIN", "orphan NOT_SENT", "waiting COMPLETED")
	printer.awaitPrinted(t, "whole")
}

// The process is killed in the middle of a ticket: what is on disk at that moment is all the next one has.
func TestAJobCutByACrashIsNotPrintedAgain(t *testing.T) {
	started := make(chan struct{}, 1)
	stuck := startPrinter(t, "127.0.0.1:0", func(connection *net.TCPConn) {
		_ = connection.SetReadBuffer(4096)
		_, _ = connection.Read(make([]byte, 1))
		started <- struct{}{}
		time.Sleep(time.Second)
	})
	directory, crashed := t.TempDir(), t.TempDir()
	first := newBox(t, directory, "boot-1", map[string]string{"kitchen": stuck.listener.Addr().String()})
	first.service.timing.stall = time.Minute
	first.run(t)
	first.print(t, "j1", "kitchen", 60, strings.Repeat("x", maxJobBytes))
	<-started
	if err := os.CopyFS(crashed, os.DirFS(directory)); err != nil {
		t.Fatal(err)
	}

	printer := startPrinter(t, "127.0.0.1:0", nil)
	startBox(t, crashed, "boot-1", map[string]string{"kitchen": printer.listener.Addr().String()}).awaitResults(t, "j1 UNCERTAIN")
	if printed := printer.printed(); len(printed) != 0 {
		t.Error("the ticket was printed again")
	}
}

func TestAfterAPowerCutOldJobsAreReturnedNotPrinted(t *testing.T) {
	directory, address := t.TempDir(), closedAddress(t)
	first := startBox(t, directory, "boot-1", map[string]string{"kitchen": address})
	first.print(t, "old", "kitchen", 3600, "from before the cut")
	first.stop()

	printer := startPrinter(t, address, nil)
	second := startBox(t, directory, "boot-2", map[string]string{"kitchen": address})
	second.awaitResults(t, "old NOT_SENT")
	if printed := printer.printed(); len(printed) != 0 || len(bytesLeft(t, directory)) != 0 {
		t.Errorf("printed %q", printed)
	}
}

func TestResultsWaitForTheConnectionEvenAcrossARestart(t *testing.T) {
	printer := startPrinter(t, "127.0.0.1:0", nil)
	directory, addresses := t.TempDir(), map[string]string{"kitchen": printer.listener.Addr().String()}
	first := newBox(t, directory, "boot-1", addresses)
	first.setOffline(true)
	first.run(t)
	first.print(t, "j1", "kitchen", 60, "x")
	for deadline := time.Now().Add(5 * time.Second); len(printer.printed()) == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	first.stop()

	second := startBox(t, directory, "boot-1", addresses)
	second.awaitResults(t, "j1 COMPLETED")
	second.stop()
	third := startBox(t, directory, "boot-1", addresses)
	time.Sleep(50 * time.Millisecond)
	third.awaitResults(t)
}

func TestStoppingLetsATicketFinishWithinALimit(t *testing.T) {
	started := make(chan struct{}, 1)
	printer := startPrinter(t, "127.0.0.1:0", func(connection *net.TCPConn) {
		_ = connection.SetReadBuffer(4096)
		started <- struct{}{}
		time.Sleep(3 * time.Second)
	})
	directory, addresses := t.TempDir(), map[string]string{"kitchen": printer.listener.Addr().String()}
	first := newBox(t, directory, "boot-1", addresses)
	first.service.timing.stall = time.Minute
	first.run(t)
	first.print(t, "j1", "kitchen", 60, strings.Repeat("x", maxJobBytes))
	<-started

	stoppedAt := time.Now()
	first.stop()
	if took := time.Since(stoppedAt); took > 2*time.Second {
		t.Errorf("stopping took %s", took)
	}
	if _, err := first.service.Handle(t.Context(), adapter.Request{Body: json.RawMessage(`{"jobId":"j2","printerId":"kitchen","ttlSec":60,"data":"eA=="}`)}); err == nil || errors.Is(err, adapter.ErrRejected) {
		t.Errorf("a stopped service must accept nothing: %v", err)
	}
	startBox(t, directory, "boot-1", addresses).awaitResults(t, "j1 UNCERTAIN")
}

func TestJobsThatAreNotAcceptable(t *testing.T) {
	box := newBox(t, t.TempDir(), "boot-1", map[string]string{"kitchen": closedAddress(t)})
	for name, body := range map[string]string{
		"a path as id":                       `{"jobId":"../x","printerId":"kitchen","ttlSec":60,"data":"eA=="}`,
		"another printer":                    `{"jobId":"j","printerId":"bar","ttlSec":60,"data":"eA=="}`,
		"an address":                         `{"jobId":"j","printerId":"kitchen","ttlSec":60,"data":"eA==","host":"10.0.0.9"}`,
		"no time to live":                    `{"jobId":"j","printerId":"kitchen","data":"eA=="}`,
		"a day to live":                      `{"jobId":"j","printerId":"kitchen","ttlSec":86400,"data":"eA=="}`,
		"an overflow":                        `{"jobId":"j","printerId":"kitchen","ttlSec":9223372036854775807,"data":"eA=="}`,
		"nothing to print":                   `{"jobId":"j","printerId":"kitchen","ttlSec":60}`,
		"two sources":                        `{"jobId":"j","printerId":"kitchen","ttlSec":60,"data":"eA==","url":"https://x/y"}`,
		"a download with no host configured": `{"jobId":"j","printerId":"kitchen","ttlSec":60,"url":"https://x/y","sha256":"` + strings.Repeat("a", 64) + `"}`,
	} {
		if _, err := box.service.Handle(t.Context(), adapter.Request{Body: json.RawMessage(body)}); !errors.Is(err, adapter.ErrRejected) {
			t.Errorf("%s: expected a refusal, got %v", name, err)
		}
	}
	for index := range maxWaitingPerPrinter {
		box.print(t, fmt.Sprintf("j%d", index), "kitchen", 60, "x")
	}
	if _, err := box.service.Handle(t.Context(), adapter.Request{Body: json.RawMessage(`{"jobId":"more","printerId":"kitchen","ttlSec":60,"data":"eA=="}`)}); !errors.Is(err, adapter.ErrRejected) {
		t.Errorf("a full queue must refuse: %v", err)
	}
}

func TestSettingsAreValidated(t *testing.T) {
	for _, settings := range []string{
		`{}`, `{"printers":[{"id":"a","host":"10.0.0.1","language":"pcl"}]}`,
		`{"printers":[{"id":"a","host":"8.8.8.8"}]}`, `{"printers":[{"id":"a","host":"127.0.0.1"}]}`, `{"printers":[{"id":"a","host":"169.254.169.254"}]}`, `{"printers":[{"id":"a","host":"printer.local"}]}`,
		`{"printers":[{"id":"a b","host":"10.0.0.1"}]}`, `{"printers":[{"id":"a","host":"10.0.0.1","port":70000}]}`,
		`{"printers":[{"id":"a","host":"10.0.0.1"},{"id":"a","host":"10.0.0.2"}]}`, `{"printers":[{"id":"a","host":"10.0.0.1"},{"id":"b","host":"10.0.0.1","port":9100}]}`,
	} {
		if _, err := configure(json.RawMessage(settings), adapter.Access{}); err == nil {
			t.Errorf("expected %s to be refused", settings)
		}
	}
}

func TestALargeJobIsDownloadedAndVerified(t *testing.T) {
	ticket := bytes.Repeat([]byte("logo"), 100_000)
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/moved" {
			http.Redirect(writer, request, "https://127.0.0.1:1/other", http.StatusFound)
			return
		}
		_, _ = writer.Write(ticket)
	}))
	defer server.Close()
	printer := startPrinter(t, "127.0.0.1:0", nil)
	box := newBox(t, t.TempDir(), "boot-1", map[string]string{"kitchen": printer.listener.Addr().String()})
	box.service.downloadHost = strings.TrimPrefix(server.URL, "https://")
	box.service.downloader.Transport = server.Client().Transport
	box.run(t)
	digest := sha256.Sum256(ticket)
	send := func(jobID string, link string, sum string) error {
		_, err := box.service.Handle(t.Context(), adapter.Request{Body: fmt.Appendf(nil, `{"jobId":%q,"printerId":"kitchen","ttlSec":60,"url":%q,"sha256":%q}`, jobID, link, sum)})
		return err
	}

	for name, err := range map[string]error{
		"another host":   send("j1", "https://evil.example/ticket", hex.EncodeToString(digest[:])),
		"without TLS":    send("j2", "http://"+box.service.downloadHost+"/ticket", hex.EncodeToString(digest[:])),
		"a user in it":   send("j3", "https://a@"+box.service.downloadHost+"/ticket", hex.EncodeToString(digest[:])),
		"wrong checksum": send("j4", server.URL+"/ticket?secret=1", strings.Repeat("a", 64)),
		"a redirect":     send("j5", server.URL+"/moved?secret=1", hex.EncodeToString(digest[:])),
	} {
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: expected an error without the link, got %v", name, err)
		}
	}
	if err := send("good", server.URL+"/ticket", hex.EncodeToString(digest[:])); err != nil {
		t.Fatal(err)
	}
	box.awaitResults(t, "good COMPLETED")
	printer.awaitPrinted(t, string(ticket))
}

func TestOldResultsAreForgottenAndBrokenFilesIgnored(t *testing.T) {
	directory := t.TempDir()
	box := newBox(t, directory, "boot-1", map[string]string{"kitchen": closedAddress(t)})
	box.service.mu.Lock()
	if err := box.service.loadLocked(); err != nil {
		t.Fatal(err)
	}
	for index := range maxFinishedJobs + 5 {
		finished := &job{JobID: fmt.Sprintf("j%d", index), Sequence: int64(index), State: stateCompleted, IsReported: true}
		box.service.store.jobs[finished.JobID] = finished
		_ = os.WriteFile(box.service.store.path(finished.JobID), fmt.Appendf(nil, `{"jobId":%q,"state":"COMPLETED"}`, finished.JobID), 0o600)
	}
	box.service.forgetOldLocked()
	_, isOldKnown := box.service.store.jobs["j4"]
	if len(box.service.store.jobs) != maxFinishedJobs || isOldKnown {
		t.Errorf("%d remembered", len(box.service.store.jobs))
	}
	box.service.mu.Unlock()

	_ = os.WriteFile(filepath.Join(directory, "broken.json"), []byte("{"), 0o600)
	_ = os.WriteFile(filepath.Join(directory, "stray.bin"), []byte("x"), 0o600)
	reopened, err := openStore(directory)
	if err != nil || len(reopened.jobs) != maxFinishedJobs || len(bytesLeft(t, directory)) != 0 {
		t.Fatalf("%v", err)
	}
}

// A cable pulled right after connecting: the whole ticket fits in the box's own buffer, so only the
// missing acknowledgements tell. It needs a Linux container that may drop packets:
//
//	docker run --rm --cap-add NET_ADMIN -e ALDABA_NETEM=1 ... (docs/printing.md)
func TestAnUnpluggedPrinterIsNeverReportedAsCompleted(t *testing.T) {
	if os.Getenv("ALDABA_NETEM") == "" {
		t.Skip("set ALDABA_NETEM=1 in a container with NET_ADMIN and tc")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	box := newBox(t, t.TempDir(), "boot-1", map[string]string{"kitchen": listener.Addr().String()})
	connection, err := box.service.printers["kitchen"].connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if output, err := exec.Command("tc", "qdisc", "add", "dev", "lo", "root", "netem", "loss", "100%").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, output)
	}
	defer exec.Command("tc", "qdisc", "del", "dev", "lo", "root").Run()

	written, err := writeAll(connection, []byte("a short ticket"), time.Second)
	if err != nil || written != 14 {
		t.Fatalf("the system takes the ticket even so, or this test proves nothing: %d %v", written, err)
	}
	if err := awaitDelivery(connection, time.Second); !errors.Is(err, errNotTaken) {
		t.Fatalf("expected the printer not to have it, got %v", err)
	}
}
