package breakglass

import (
	"io"
	"log/slog"
	"net"
	"sync"
)

// fakeStarter stands in for dropbear: it records the command line and serves an echo on the
// address the session expects dropbear on.
type fakeStarter struct {
	mu      sync.Mutex
	argv    [][]string
	daemons []*fakeDaemon
	listen  string
}

type fakeDaemon struct {
	listener net.Listener
	done     chan struct{}
	once     sync.Once
}

func (starter *fakeStarter) Start(name string, args []string, _ *slog.Logger) (runningDaemon, error) {
	listener, err := net.Listen("tcp", starter.listen)
	if err != nil {
		return nil, err
	}
	daemon := &fakeDaemon{listener: listener, done: make(chan struct{})}
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				_, _ = io.Copy(connection, connection)
			}()
		}
	}()
	starter.mu.Lock()
	defer starter.mu.Unlock()
	starter.argv = append(starter.argv, append([]string{name}, args...))
	starter.daemons = append(starter.daemons, daemon)
	return daemon, nil
}

func (starter *fakeStarter) lastDaemon() *fakeDaemon {
	starter.mu.Lock()
	defer starter.mu.Unlock()
	if len(starter.daemons) == 0 {
		return nil
	}
	return starter.daemons[len(starter.daemons)-1]
}

func (daemon *fakeDaemon) pid() int { return 4242 }

func (daemon *fakeDaemon) exited() <-chan struct{} { return daemon.done }

func (daemon *fakeDaemon) stop() {
	daemon.once.Do(func() {
		_ = daemon.listener.Close()
		close(daemon.done)
	})
}

func (daemon *fakeDaemon) isStopped() bool {
	select {
	case <-daemon.done:
		return true
	default:
		return false
	}
}
