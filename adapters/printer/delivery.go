package printer

import (
	"errors"
	"io"
	"net"
	"time"
)

const writeChunkBytes = 4 << 10

// writeAll returns how many bytes the system took. The limit is per piece, so a slow printer with a
// long ticket is fine and a stopped one is not.
func writeAll(connection net.Conn, data []byte, stall time.Duration) (int, error) {
	written := 0
	for written < len(data) {
		_ = connection.SetWriteDeadline(time.Now().Add(stall))
		count, err := connection.Write(data[written:min(written+writeChunkBytes, len(data))])
		written += count
		if err != nil {
			return written, err
		}
	}
	return written, nil
}

var errNotTaken = errors.New("the printer stopped accepting data")

// awaitDelivery waits until the printer has acknowledged every byte. Writing alone proves nothing: a
// whole ticket fits in the box's own buffer, even if the printer was just unplugged.
func awaitDelivery(connection *net.TCPConn, stall time.Duration) error {
	lastPending := -1
	deadline := time.Now().Add(stall)
	answer := make([]byte, 256)
	for {
		pending, err := pendingBytes(connection)
		if err != nil {
			return err
		}
		if pending == 0 {
			return nil
		}
		if pending != lastPending {
			lastPending, deadline = pending, time.Now().Add(stall)
		}
		if time.Now().After(deadline) {
			return errNotTaken
		}
		// Reading notices a broken connection and serves as the pause. What a printer says is not used.
		_ = connection.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		var timeout net.Error
		if _, err := connection.Read(answer); err != nil && !(errors.As(err, &timeout) && timeout.Timeout()) {
			if !errors.Is(err, io.EOF) {
				return err
			}
			time.Sleep(20 * time.Millisecond) // it closed its side, but may still be acknowledging
		}
	}
}

func describe(err error) string {
	var timeout net.Error
	if errors.Is(err, errNotTaken) || (errors.As(err, &timeout) && timeout.Timeout()) {
		return errNotTaken.Error()
	}
	if errors.Is(err, net.ErrClosed) {
		return "the box stopped while printing"
	}
	return "the connection to the printer was lost"
}
