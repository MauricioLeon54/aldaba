package tunnel

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

var silentLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestMessageWireFormat(t *testing.T) {
	// Hand-encoded per Message.proto: type=2 (08 02), streamId=1 (10 01), serviceId="SSH" (2a 03 ...).
	encoded := Message{Type: TypeStreamStart, StreamID: 1, ServiceID: "SSH"}.Marshal()
	if want := []byte{0x08, 0x02, 0x10, 0x01, 0x2a, 0x03, 'S', 'S', 'H'}; !bytes.Equal(encoded, want) {
		t.Fatalf("encoded % x, want % x", encoded, want)
	}

	original := Message{Type: TypeData, StreamID: 300, Ignorable: true, Payload: []byte{0, 1, 2}, ServiceID: "SSH", AvailableServiceIDs: []string{"SSH", "VNC"}}
	// Append field 7 (connectionId, V3) and an unknown fixed32 field: both must be skipped.
	withUnknown := append(original.Marshal(), 0x38, 0x05, 0x45, 1, 2, 3, 4)
	decoded, err := Unmarshal(withUnknown)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Type != original.Type || decoded.StreamID != 300 || !decoded.Ignorable || !bytes.Equal(decoded.Payload, original.Payload) ||
		decoded.ServiceID != "SSH" || strings.Join(decoded.AvailableServiceIDs, ",") != "SSH,VNC" {
		t.Fatalf("decoded %+v", decoded)
	}

	negative, err := Unmarshal(Message{Type: TypeData, StreamID: -5}.Marshal())
	if err != nil || negative.StreamID != -5 {
		t.Fatalf("negative stream id: %+v %v", negative, err)
	}
	for _, malformed := range [][]byte{{0x22, 0x05, 'a'}, {0x08}, {0x0b}} {
		if _, err := Unmarshal(malformed); err == nil {
			t.Errorf("% x: expected an error", malformed)
		}
	}
}

func TestEndpoint(t *testing.T) {
	endpoint, err := Endpoint("us-east-1", ModeDestination)
	if err != nil || endpoint != "wss://data.tunneling.iot.us-east-1.amazonaws.com:443/tunnel?local-proxy-mode=destination" {
		t.Fatalf("%s %v", endpoint, err)
	}
	for _, region := range []string{"", "us-east-1.evil.com/x", "US-EAST-1", "us-east-1#"} {
		if _, err := Endpoint(region, ModeSource); err == nil {
			t.Errorf("%q: expected an error", region)
		}
	}
}

// fakeService is the tunneling service side of one connection: it checks the handshake and hands
// the test a Conn speaking the same framing.
func fakeService(t *testing.T, wantMode Mode, serve func(*Conn)) string {
	t.Helper()
	upgrader := websocket.Upgrader{Subprotocols: []string{Subprotocol}}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/tunnel" || request.URL.Query().Get("local-proxy-mode") != string(wantMode) || request.Header.Get("access-token") != "token-123" {
			http.Error(writer, "forbidden", http.StatusForbidden)
			return
		}
		ws, err := upgrader.Upgrade(writer, request, nil)
		if err != nil {
			return
		}
		serve(&Conn{ws: ws, stopPing: make(chan struct{})})
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/tunnel?local-proxy-mode=" + string(wantMode)
}

func receiveType(t *testing.T, conn *Conn, want MessageType) Message {
	t.Helper()
	message, err := conn.Receive()
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	if message.Type != want {
		t.Fatalf("got %+v, want type %d", message, want)
	}
	return message
}

func framed(messages ...Message) []byte {
	var stream []byte
	for _, message := range messages {
		encoded := message.Marshal()
		stream = binary.BigEndian.AppendUint16(stream, uint16(len(encoded)))
		stream = append(stream, encoded...)
	}
	return stream
}

func TestDialRefusesAWrongToken(t *testing.T) {
	endpoint := fakeService(t, ModeDestination, func(*Conn) {})
	_, err := Dial(context.Background(), endpoint, "not-the-token")
	if err == nil || !strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "not-the-token") {
		t.Fatalf("expected a 403 refusal without the token, got %v", err)
	}
}

func TestServeDestinationRelaysOneStreamAtATime(t *testing.T) {
	// The local service: echoes, and closes on "bye".
	localListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer localListener.Close()
	localClosed := make(chan struct{}, 4)
	go func() {
		for {
			local, err := localListener.Accept()
			if err != nil {
				return
			}
			go func() {
				buffer := make([]byte, 1024)
				for {
					read, err := local.Read(buffer)
					if err != nil || string(buffer[:read]) == "bye" {
						_ = local.Close()
						localClosed <- struct{}{}
						return
					}
					_, _ = local.Write(buffer[:read])
				}
			}()
		}
	}()

	done := make(chan struct{})
	endpoint := fakeService(t, ModeDestination, func(service *Conn) {
		defer close(done)
		start := framed(Message{Type: TypeServiceIDs, AvailableServiceIDs: []string{"SSH"}}, Message{Type: TypeStreamStart, StreamID: 7, ServiceID: "SSH"})
		data := framed(Message{Type: TypeData, StreamID: 7, ServiceID: "SSH", Payload: []byte("hello")})
		// Two messages in one frame, then one message split across two frames.
		_ = service.ws.WriteMessage(websocket.BinaryMessage, start)
		_ = service.ws.WriteMessage(websocket.BinaryMessage, data[:3])
		_ = service.ws.WriteMessage(websocket.BinaryMessage, data[3:])
		echoed := receiveType(t, service, TypeData)
		if echoed.StreamID != 7 || echoed.ServiceID != "SSH" || string(echoed.Payload) != "hello" {
			t.Errorf("echo %+v", echoed)
		}
		// Stale data for another stream is dropped; a reset of the active stream closes the local side.
		_ = service.Send(Message{Type: TypeData, StreamID: 3, ServiceID: "SSH", Payload: []byte("stale")})
		_ = service.Send(Message{Type: TypeStreamReset, StreamID: 7, ServiceID: "SSH"})
		select {
		case <-localClosed:
		case <-time.After(5 * time.Second):
			t.Error("STREAM_RESET did not close the local connection")
		}
		// A second stream; the local side closing it is reported as STREAM_RESET.
		_ = service.Send(Message{Type: TypeStreamStart, StreamID: 8, ServiceID: "SSH"})
		_ = service.Send(Message{Type: TypeData, StreamID: 8, ServiceID: "SSH", Payload: []byte("bye")})
		if reset := receiveType(t, service, TypeStreamReset); reset.StreamID != 8 || reset.ServiceID != "SSH" {
			t.Errorf("reset %+v", reset)
		}
		// Another service's stream is refused without touching the local service.
		_ = service.Send(Message{Type: TypeStreamStart, StreamID: 9, ServiceID: "VNC"})
		if reset := receiveType(t, service, TypeStreamReset); reset.StreamID != 9 {
			t.Errorf("reset %+v", reset)
		}
		_ = service.Close()
	})

	conn, err := Dial(context.Background(), endpoint, "token-123")
	if err != nil {
		t.Fatal(err)
	}
	dialLocal := func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", localListener.Addr().String())
	}
	err = ServeDestination(context.Background(), conn, "SSH", dialLocal, silentLogger)
	if err == nil || !strings.Contains(err.Error(), "tunnel closed") {
		t.Fatalf("expected the tunnel to close, got %v", err)
	}
	<-done
}

func TestServeDestinationRefusesATunnelWithoutTheService(t *testing.T) {
	endpoint := fakeService(t, ModeDestination, func(service *Conn) {
		_ = service.Send(Message{Type: TypeServiceIDs, AvailableServiceIDs: []string{"VNC"}})
		time.Sleep(time.Second)
	})
	conn, err := Dial(context.Background(), endpoint, "token-123")
	if err != nil {
		t.Fatal(err)
	}
	err = ServeDestination(context.Background(), conn, "SSH", nil, silentLogger)
	if err == nil || !strings.Contains(err.Error(), "not \"SSH\"") {
		t.Fatalf("got %v", err)
	}
}

func TestServeSourceStartsAStreamPerConnection(t *testing.T) {
	done := make(chan struct{})
	endpoint := fakeService(t, ModeSource, func(service *Conn) {
		defer close(done)
		_ = service.Send(Message{Type: TypeServiceIDs, AvailableServiceIDs: []string{"SSH"}})
		start := receiveType(t, service, TypeStreamStart)
		if start.StreamID != 1 || start.ServiceID != "SSH" {
			t.Errorf("start %+v", start)
		}
		if data := receiveType(t, service, TypeData); string(data.Payload) != "ping" || data.StreamID != 1 {
			t.Errorf("data %+v", data)
		}
		_ = service.Send(Message{Type: TypeData, StreamID: 1, ServiceID: "SSH", Payload: []byte("pong")})
		if reset := receiveType(t, service, TypeStreamReset); reset.StreamID != 1 {
			t.Errorf("reset %+v", reset)
		}
		_ = service.Close()
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	conn, err := Dial(context.Background(), endpoint, "token-123")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- ServeSource(context.Background(), conn, "SSH", listener, silentLogger) }()

	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = client.Write([]byte("ping"))
	answer := make([]byte, 4)
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(client, answer); err != nil || string(answer) != "pong" {
		t.Fatalf("answer %q %v", answer, err)
	}
	_ = client.Close()
	<-done
	select {
	case err := <-served:
		if err == nil {
			t.Fatal("expected ServeSource to end with the tunnel")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ServeSource did not return after the tunnel closed")
	}
}

func TestServeEndsWhenTheContextEnds(t *testing.T) {
	endpoint := fakeService(t, ModeDestination, func(service *Conn) {
		_, _ = service.Receive() // blocks until the client closes
	})
	conn, err := Dial(context.Background(), endpoint, "token-123")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- ServeDestination(ctx, conn, "SSH", nil, silentLogger) }()
	cancel()
	select {
	case err := <-served:
		if err != context.Canceled {
			t.Fatalf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ServeDestination ignored its context")
	}
}

// Bench, 2026-10-01: the real service never answered our pings, and a read deadline tied to them
// killed both ends of every tunnel 60 s after it opened, with the SSH session still idle.
func TestAnIdleTunnelSurvivesAServiceThatNeverAnswersPings(t *testing.T) {
	previous := pingInterval
	pingInterval = 20 * time.Millisecond
	t.Cleanup(func() { pingInterval = previous })

	endpoint := fakeService(t, ModeDestination, func(service *Conn) {
		// Not reading means our pings are never answered: exactly what the service did.
		time.Sleep(10 * pingInterval)
		_ = service.Send(Message{Type: TypeData, StreamID: 1, Payload: []byte("still here")})
		time.Sleep(100 * time.Millisecond)
	})

	conn, err := Dial(context.Background(), endpoint, "token-123")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if message := receiveType(t, conn, TypeData); string(message.Payload) != "still here" {
		t.Fatalf("got %+v", message)
	}
}

func TestServeSourceRelaysAnInMemoryPipe(t *testing.T) {
	endpoint := fakeService(t, ModeSource, func(service *Conn) {
		_ = service.Send(Message{Type: TypeServiceIDs, AvailableServiceIDs: []string{"SSH"}})
		receiveType(t, service, TypeStreamStart)
		data := receiveType(t, service, TypeData)
		_ = service.Send(Message{Type: TypeData, StreamID: data.StreamID, ServiceID: "SSH", Payload: []byte("pong")})
		receiveType(t, service, TypeStreamReset)
		_ = service.Close()
	})
	conn, err := Dial(context.Background(), endpoint, "token-123")
	if err != nil {
		t.Fatal(err)
	}
	listener := NewPipeListener()
	served := make(chan error, 1)
	go func() { served <- ServeSource(context.Background(), conn, "SSH", listener, silentLogger) }()

	client, err := listener.Dial()
	if err != nil {
		t.Fatal(err)
	}
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = client.Write([]byte("ping"))
	answer := make([]byte, 4)
	if _, err := io.ReadFull(client, answer); err != nil || string(answer) != "pong" {
		t.Fatalf("answer %q %v", answer, err)
	}
	_ = client.Close()
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("ServeSource did not return after the tunnel closed")
	}
	_ = listener.Close()
	if _, err := listener.Dial(); err == nil {
		t.Fatal("Dial on a closed listener must fail")
	}
}
