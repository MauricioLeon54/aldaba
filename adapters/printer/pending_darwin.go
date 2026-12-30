package printer

import (
	"net"

	"golang.org/x/sys/unix"
)

// soNwrite is SO_NWRITE: bytes in the send buffer, sent or not, that were not acknowledged.
const soNwrite = 0x1024

// pendingBytes is the macOS version, so tests on a developer's Mac prove the same thing as on the box.
func pendingBytes(connection *net.TCPConn) (int, error) {
	raw, err := connection.SyscallConn()
	if err != nil {
		return 0, err
	}
	pending, socketError := 0, 0
	var pendingErr, optionErr error
	if err := raw.Control(func(descriptor uintptr) {
		pending, pendingErr = unix.GetsockoptInt(int(descriptor), unix.SOL_SOCKET, soNwrite)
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
