package httprelay

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
)

var testCalls = map[string]Call{
	"pay": {Method: http.MethodPost, Path: "/pay"},
	"status": {Method: http.MethodGet, Path: "/status", Query: func(body json.RawMessage) (url.Values, error) {
		var fields map[string]string
		if json.Unmarshal(body, &fields) != nil || len(fields) != 1 || fields["id"] == "" {
			return nil, errors.New("status takes exactly an id")
		}
		return url.Values{"id": {fields["id"]}}, nil
	}},
}

func newService(t *testing.T, handler http.HandlerFunc, timeoutMs int, credentials *adapter.Credentials) adapter.Service {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	service, err := New("till", testCalls).Configure(fmt.Appendf(nil, `{"host":%q,"port":%s,"timeoutMs":%d}`, host, port, timeoutMs),
		adapter.Access{Credentials: func() *adapter.Credentials { return credentials }, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestTheBodyIsSentByteForByteWithTheCredentialsOnlyInTheHeader(t *testing.T) {
	const body = `{ "amount": 45.10,  "z":1, "a":2 }`
	service := newService(t, func(writer http.ResponseWriter, request *http.Request) {
		received, _ := io.ReadAll(request.Body)
		username, password, _ := request.BasicAuth()
		if string(received) != body || request.Method != http.MethodPost || request.URL.String() != "/pay" || username != "operator" || password != "pw" {
			t.Errorf("%s %s %s", request.Method, request.URL, received)
		}
		writer.WriteHeader(http.StatusConflict)
		_, _ = writer.Write([]byte("already paid"))
	}, 1000, &adapter.Credentials{Username: "operator", Password: "pw"})

	result, err := service.Handle(t.Context(), adapter.Request{Operation: "pay", Body: json.RawMessage(body)})

	if err != nil || result != (Result{Status: http.StatusConflict, Body: "already paid"}) {
		t.Fatalf("an error status is still an answer: %+v %v", result, err)
	}
}

func TestAQueryIsBuiltOnlyFromKnownFields(t *testing.T) {
	var calls atomic.Int32
	service := newService(t, func(_ http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		if request.URL.RawQuery != "id=a%26b%3Dc" {
			t.Errorf("query %q", request.URL.RawQuery)
		}
	}, 1000, nil)

	if _, err := service.Handle(t.Context(), adapter.Request{Operation: "status", Body: json.RawMessage(`{"id":"a&b=c"}`)}); err != nil {
		t.Fatal(err)
	}
	for _, request := range []adapter.Request{
		{Operation: "status", Body: json.RawMessage(`{"id":"1","host":"10.0.0.9"}`)},
		{Operation: "refund", Body: json.RawMessage(`{}`)},
	} {
		if _, err := service.Handle(t.Context(), request); !errors.Is(err, adapter.ErrRejected) {
			t.Errorf("%s: expected a refusal, got %v", request.Operation, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("a refused request reached the device: %d calls", calls.Load())
	}
}

func TestATimeoutIsReportedAndNeverRetried(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	service := newService(t, func(http.ResponseWriter, *http.Request) { calls.Add(1); <-release }, 50, nil)
	defer close(release)

	_, err := service.Handle(t.Context(), adapter.Request{Operation: "pay", Body: json.RawMessage(`{}`)})

	var timeout interface{ Timeout() bool }
	if !errors.As(err, &timeout) || !timeout.Timeout() || calls.Load() != 1 {
		t.Fatalf("%d calls, %v", calls.Load(), err)
	}
}

func TestARedirectIsNeverFollowed(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the redirect was followed") }))
	defer other.Close()
	service := newService(t, func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, other.URL, http.StatusFound)
	}, 1000, nil)
	result, err := service.Handle(t.Context(), adapter.Request{Operation: "pay"})
	if err != nil || result.(Result).Status != http.StatusFound {
		t.Fatalf("%+v %v", result, err)
	}
}

func TestAHugeAnswerIsAnErrorNotATruncatedResult(t *testing.T) {
	service := newService(t, func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write(make([]byte, maxResponseBytes+1))
	}, 5000, nil)
	if _, err := service.Handle(t.Context(), adapter.Request{Operation: "pay"}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestSettingsAreValidated(t *testing.T) {
	for _, settings := range []string{`[]`, `{"port":80}`, `{"host":"http://10.0.0.1","port":80}`, `{"host":"a@b","port":80}`, `{"host":"10.0.0.1/x","port":80}`, `{"host":"10.0.0.1","port":0}`, `{"host":"10.0.0.1","port":80,"timeoutMs":0}`} {
		if _, err := New("till", testCalls).Configure(json.RawMessage(settings), adapter.Access{}); err == nil {
			t.Errorf("expected %s to be refused", settings)
		}
	}
}

func TestCheckOnlyConnects(t *testing.T) {
	service := newService(t, func(http.ResponseWriter, *http.Request) { t.Error("a check must not call the device") }, 1000, nil)
	if health := service.Check(t.Context()); len(health) != 1 || !health[0].Reachable {
		t.Fatalf("%+v", health)
	}
	closed, _ := New("till", testCalls).Configure(json.RawMessage(`{"host":"127.0.0.1","port":1}`), adapter.Access{})
	if health := closed.Check(t.Context()); health[0].Reachable || health[0].Latency > time.Minute {
		t.Fatalf("%+v", health)
	}
}
