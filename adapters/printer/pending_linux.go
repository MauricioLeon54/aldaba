package printer

import (
	"net"

	"golang.org/x/sys/unix"
)

// pendingBytes is how much of what was written the printer has not acknowledged yet.
func pendingBytes(connection *net.TCPConn) (int, error) {
	raw, err := connection.SyscallConn()
	if err != nil {
		return 0, err
	}
	pending, socketError := 0, 0
	var pendingErr, optionErr error
	if err := raw.Control(func(descriptor uintptr) {
		pending, pendingErr = unix.IoctlGetInt(int(descriptor), unix.SIOCOUTQ)
		// Read after the count: a reset connection may have dropped what it had not sent.
		socketError, optionErr = unix.GetsockoptInt(int(descriptor), unix.SOL_SOCKET, unix.SO_ERROR)
	}); err != nil {
		return 0, err
	}
	if pendingErr != nil {
		return 0, pendingErr
	}
	if optionErr != nil {
		return 0, optionErr
	}
	if socketError != 0 {
		return 0, unix.Errno(socketError)
	}
	return pending, nil
}
