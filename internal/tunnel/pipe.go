package tunnel

import (
	"net"
	"sync"
)

// PipeListener is an in-memory net.Listener for ServeSource: Dial hands one end of a net.Pipe to
// the relay and returns the other, so an in-process client (the operator tool's SSH client) reaches
// the tunnel without opening a port another local process could connect to first.
type PipeListener struct {
	conns     chan net.Conn
	done      chan struct{}
	closeOnce sync.Once
}

func NewPipeListener() *PipeListener {
	return &PipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
}

// Dial blocks until the relay accepts the connection, or fails once the listener is closed.
func (listener *PipeListener) Dial() (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case listener.conns <- server:
		return client, nil
	case <-listener.done:
		_ = client.Close()
		_ = server.Close()
		return nil, net.ErrClosed
	}
}

func (listener *PipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-listener.conns:
		return conn, nil
	case <-listener.done:
		return nil, net.ErrClosed
	}
}

func (listener *PipeListener) Close() error {
	listener.closeOnce.Do(func() { close(listener.done) })
	return nil
}

func (listener *PipeListener) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }
