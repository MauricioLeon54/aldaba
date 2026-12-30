package tunnel

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Mode is the local-proxy-mode of a connection; it must match the mode of the access token.
type Mode string

const (
	ModeSource      Mode = "source"
	ModeDestination Mode = "destination"
)

const (
	Subprotocol = "aws.iot.securetunneling-2.0"
	// maxFrameBytes is the largest WebSocket frame the service sends or accepts.
	maxFrameBytes = 131076
	// maxAccessTokenBytes: the service rejects a handshake request over 4 KiB, token included.
	maxAccessTokenBytes = 3 * 1024
	handshakeTimeout    = 15 * time.Second
	writeTimeout        = 15 * time.Second
)

// pingInterval is a variable only so a test can shorten it.
var pingInterval = 20 * time.Second

var regionPattern = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)

// ValidRegion reports whether region looks like an AWS region name, so it can go into a hostname.
func ValidRegion(region string) bool {
	return regionPattern.MatchString(region)
}

// Endpoint is the regional tunneling data endpoint for mode.
func Endpoint(region string, mode Mode) (string, error) {
	if !ValidRegion(region) {
		return "", fmt.Errorf("region %q is not an AWS region name", region)
	}
	return "wss://data.tunneling.iot." + region + ".amazonaws.com:443/tunnel?local-proxy-mode=" + url.QueryEscape(string(mode)), nil
}

// Conn is one tunnel connection. Send is safe for concurrent use; Receive must be called from a
// single goroutine.
type Conn struct {
	ws       *websocket.Conn
	writeMu  sync.Mutex
	pending  []byte
	stopPing chan struct{}
	stopOnce sync.Once
}

// Dial connects to endpoint with the access token in the access-token header. The token is never
// part of any error this returns.
func Dial(ctx context.Context, endpoint string, token string) (*Conn, error) {
	if token == "" || len(token) > maxAccessTokenBytes {
		return nil, errors.New("access token is missing or too long")
	}
	dialer := websocket.Dialer{
		Proxy:            nil,
		HandshakeTimeout: handshakeTimeout,
		Subprotocols:     []string{Subprotocol},
		ReadBufferSize:   maxFrameBytes,
		WriteBufferSize:  maxFrameBytes,
	}
	ws, response, err := dialer.DialContext(ctx, endpoint, http.Header{"access-token": []string{token}})
	if err != nil {
		if response != nil {
			// 4xx: refused (bad, used or expired token, wrong mode or region); never retried.
			return nil, fmt.Errorf("tunnel handshake refused: HTTP %d (channel-id %q)", response.StatusCode, response.Header.Get("channel-id"))
		}
		return nil, fmt.Errorf("tunnel handshake: %w", err)
	}
	if ws.Subprotocol() != Subprotocol {
		_ = ws.Close()
		return nil, fmt.Errorf("tunnel service chose subprotocol %q", ws.Subprotocol())
	}
	ws.SetReadLimit(maxFrameBytes)
	conn := &Conn{ws: ws, stopPing: make(chan struct{})}
	// No read deadline: the tunnel service does not answer our pings (bench, 2026-10-01 — both ends died
	// 60 s after connecting), and an idle SSH session is a healthy one. A dead link shows up as a failed
	// ping write, which closes the connection, or through TCP keepalive.
	go conn.keepAlive(pingInterval)
	return conn, nil
}

func (conn *Conn) keepAlive(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-conn.stopPing:
			return
		case <-ticker.C:
			if conn.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeTimeout)) != nil {
				_ = conn.ws.Close()
				return
			}
		}
	}
}

// Send writes one message, length-prefixed, as one binary frame.
func (conn *Conn) Send(message Message) error {
	if len(message.Payload) > MaxPayloadBytes {
		return fmt.Errorf("payload of %d bytes exceeds %d", len(message.Payload), MaxPayloadBytes)
	}
	encoded := message.Marshal()
	if len(encoded) > 0xFFFF {
		return fmt.Errorf("message of %d bytes does not fit the length prefix", len(encoded))
	}
	frame := binary.BigEndian.AppendUint16(make([]byte, 0, 2+len(encoded)), uint16(len(encoded)))
	frame = append(frame, encoded...)
	conn.writeMu.Lock()
	defer conn.writeMu.Unlock()
	_ = conn.ws.SetWriteDeadline(time.Now().Add(writeTimeout))
	return conn.ws.WriteMessage(websocket.BinaryMessage, frame)
}

// Receive returns the next message. Tunnel messages and WebSocket frames are not aligned: a frame
// may hold several messages or a slice of one, so the frames are read as one byte stream.
func (conn *Conn) Receive() (Message, error) {
	for {
		if len(conn.pending) >= 2 {
			length := int(binary.BigEndian.Uint16(conn.pending))
			if len(conn.pending) >= 2+length {
				encoded := conn.pending[2 : 2+length]
				conn.pending = conn.pending[2+length:]
				return Unmarshal(encoded)
			}
		}
		frameType, frame, err := conn.ws.ReadMessage()
		if err != nil {
			return Message{}, err
		}
		if frameType != websocket.BinaryMessage {
			return Message{}, errors.New("tunnel sent a non-binary frame")
		}
		conn.pending = append(conn.pending, frame...)
	}
}

// Close ends the connection; safe to call more than once and concurrently.
func (conn *Conn) Close() error {
	conn.stopOnce.Do(func() { close(conn.stopPing) })
	_ = conn.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	return conn.ws.Close()
}
