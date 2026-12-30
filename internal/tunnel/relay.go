package tunnel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"sync"
)

// relay holds the one active data stream of a single-service tunnel and pumps it both ways.
type relay struct {
	conn      *Conn
	serviceID string
	logger    *slog.Logger

	mu       sync.Mutex
	streamID int32
	local    net.Conn
}

// activate makes local the active stream, closing any previous one (a new STREAM_START replaces
// the current stream, V2 guide "StreamStart").
func (relay *relay) activate(streamID int32, local net.Conn) {
	relay.mu.Lock()
	previous := relay.local
	relay.streamID, relay.local = streamID, local
	relay.mu.Unlock()
	if previous != nil {
		_ = previous.Close()
	}
	go relay.pumpToTunnel(streamID, local)
}

// closeStream closes the active stream if it is streamID (0 matches any) and reports whether it was.
func (relay *relay) closeStream(streamID int32) bool {
	relay.mu.Lock()
	local := relay.local
	isActive := local != nil && (streamID == 0 || streamID == relay.streamID)
	if isActive {
		relay.streamID, relay.local = 0, nil
	}
	relay.mu.Unlock()
	if isActive {
		_ = local.Close()
	}
	return isActive
}

func (relay *relay) active() (int32, net.Conn) {
	relay.mu.Lock()
	defer relay.mu.Unlock()
	return relay.streamID, relay.local
}

func (relay *relay) reset(streamID int32) error {
	return relay.conn.Send(Message{Type: TypeStreamReset, StreamID: streamID, ServiceID: relay.serviceID})
}

// pumpToTunnel sends what the local side writes as DATA, and a STREAM_RESET when it closes.
func (relay *relay) pumpToTunnel(streamID int32, local net.Conn) {
	buffer := make([]byte, MaxPayloadBytes)
	for {
		read, err := local.Read(buffer)
		if read > 0 {
			if sendErr := relay.conn.Send(Message{Type: TypeData, StreamID: streamID, ServiceID: relay.serviceID, Payload: buffer[:read]}); sendErr != nil {
				relay.closeStream(streamID)
				return
			}
		}
		if err != nil {
			// Only the stream that is still active is reset: a replaced one was already superseded.
			if relay.closeStream(streamID) {
				relay.logger.Info("tunnel.stream_closed", "streamId", streamID, "by", "local")
				_ = relay.reset(streamID)
			}
			return
		}
	}
}

// serve reads the tunnel until it fails or ctx ends. onStart handles a STREAM_START.
func (relay *relay) serve(ctx context.Context, onStart func(Message) error) error {
	stop := context.AfterFunc(ctx, func() { _ = relay.conn.Close() })
	defer stop()
	defer relay.closeStream(0)
	for {
		message, err := relay.conn.Receive()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("tunnel closed: %w", err)
		}
		switch message.Type {
		case TypeServiceIDs:
			if !slices.Contains(message.AvailableServiceIDs, relay.serviceID) {
				return fmt.Errorf("tunnel offers services %q, not %q", message.AvailableServiceIDs, relay.serviceID)
			}
		case TypeStreamStart:
			if err := onStart(message); err != nil {
				return err
			}
		case TypeData:
			streamID, local := relay.active()
			if local == nil || message.StreamID != streamID {
				continue // stale data of a stream that is no longer active
			}
			if _, err := local.Write(message.Payload); err != nil && relay.closeStream(streamID) {
				_ = relay.reset(streamID)
			}
		case TypeStreamReset:
			if relay.closeStream(message.StreamID) {
				relay.logger.Info("tunnel.stream_closed", "streamId", message.StreamID, "by", "peer")
			}
		case TypeSessionReset:
			relay.closeStream(0)
		default:
			if !message.Ignorable {
				return fmt.Errorf("unexpected tunnel message type %d", message.Type)
			}
		}
	}
}

// ServeDestination relays a destination-mode tunnel: each STREAM_START for serviceID opens a new
// connection with dialLocal, and the stream is relayed until either side resets it. It returns when
// the tunnel closes or ctx ends; the tunnel connection is closed either way.
func ServeDestination(ctx context.Context, conn *Conn, serviceID string, dialLocal func(context.Context) (net.Conn, error), logger *slog.Logger) error {
	relay := &relay{conn: conn, serviceID: serviceID, logger: logger}
	return relay.serve(ctx, func(start Message) error {
		// An empty service id is a V1 peer on a single-service tunnel; anything else must be ours.
		if start.StreamID == 0 || (start.ServiceID != "" && start.ServiceID != serviceID) {
			return relay.conn.Send(Message{Type: TypeStreamReset, StreamID: start.StreamID, ServiceID: start.ServiceID})
		}
		local, err := dialLocal(ctx)
		if err != nil {
			logger.Warn("tunnel.local_dial_failed", "streamId", start.StreamID, "message", err.Error())
			return relay.reset(start.StreamID)
		}
		logger.Info("tunnel.stream_started", "streamId", start.StreamID)
		relay.activate(start.StreamID, local)
		return nil
	})
}

// ServeSource relays a source-mode tunnel: each connection accepted on listener becomes a new
// stream. One stream at a time: a connection accepted while one is active is closed at once. The
// caller owns listener and closes it after ServeSource returns.
func ServeSource(ctx context.Context, conn *Conn, serviceID string, listener net.Listener, logger *slog.Logger) error {
	relay := &relay{conn: conn, serviceID: serviceID, logger: logger}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		var nextStreamID int32
		for {
			local, err := listener.Accept()
			if err != nil {
				if !errors.Is(err, net.ErrClosed) {
					cancel(fmt.Errorf("accept: %w", err))
				}
				return
			}
			if _, active := relay.active(); active != nil {
				logger.Warn("tunnel.connection_refused", "message", "a stream is already active")
				_ = local.Close()
				continue
			}
			nextStreamID++
			if err := conn.Send(Message{Type: TypeStreamStart, StreamID: nextStreamID, ServiceID: serviceID}); err != nil {
				_ = local.Close()
				cancel(fmt.Errorf("stream start: %w", err))
				return
			}
			logger.Info("tunnel.stream_started", "streamId", nextStreamID)
			relay.activate(nextStreamID, local)
		}
	}()
	err := relay.serve(ctx, func(Message) error {
		return errors.New("a source tunnel received STREAM_START")
	})
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	return err
}
