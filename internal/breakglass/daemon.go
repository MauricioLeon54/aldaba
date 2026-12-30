package breakglass

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

// daemonStarter starts a long-running process; behind an interface so tests never run dropbear.
type daemonStarter interface {
	Start(name string, args []string, logger *slog.Logger) (runningDaemon, error)
}

type runningDaemon interface {
	pid() int
	exited() <-chan struct{}
	// stop ends the process and returns once it has exited.
	stop()
}

type execStarter struct{}

type execDaemon struct {
	command *exec.Cmd
	done    chan struct{}
}

func (execStarter) Start(name string, args []string, logger *slog.Logger) (runningDaemon, error) {
	command := exec.Command(name, args...)
	stderr, err := command.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, err
	}
	daemon := &execDaemon{command: command, done: make(chan struct{})}
	go logDaemonOutput(stderr, logger)
	go func() {
		_ = command.Wait()
		close(daemon.done)
	}()
	return daemon, nil
}

// logDaemonOutput keeps dropbear's own log (logins, key fingerprints, disconnects) in the agent's.
func logDaemonOutput(output io.Reader, logger *slog.Logger) {
	scanner := bufio.NewScanner(output)
	for scanner.Scan() {
		logger.Info("box.break_glass_dropbear", "line", textlimit.Truncate(scanner.Text(), 256))
	}
}

func (daemon *execDaemon) pid() int { return daemon.command.Process.Pid }

func (daemon *execDaemon) exited() <-chan struct{} { return daemon.done }

func (daemon *execDaemon) stop() {
	_ = daemon.command.Process.Signal(syscall.SIGTERM)
	select {
	case <-daemon.done:
	case <-time.After(dropbearStopGrace):
		_ = daemon.command.Process.Kill()
		<-daemon.done
	}
}

// waitForListener returns once address accepts a connection, or fails when the daemon exits or the
// timeout passes.
func waitForListener(address string, daemon runningDaemon, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		connection, err := net.DialTimeout("tcp", address, 200*time.Millisecond)
		if err == nil {
			_ = connection.Close()
			return nil
		}
		select {
		case <-daemon.exited():
			return errors.New("dropbear exited before listening")
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("dropbear not listening on %s after %s", address, timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// killStaleDropbear ends a session dropbear a crashed agent left behind, identified by the pid file
// and confirmed by its command line, so an unrelated process that reused the pid is never killed.
func killStaleDropbear(paths Paths, listen string, kill func(pid int) error) error {
	raw, err := os.ReadFile(paths.pidFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 1 {
		return fmt.Errorf("pid file holds %q", textlimit.Truncate(string(raw), 32))
	}
	commandLine, err := os.ReadFile(filepath.Join(paths.procRoot, strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return nil // already gone
	}
	arguments := strings.Split(string(commandLine), "\x00")
	if !strings.HasSuffix(arguments[0], "dropbear") || !strings.Contains(string(commandLine), listen) {
		return nil
	}
	return kill(pid)
}

func killProcess(pid int) error {
	return syscall.Kill(pid, syscall.SIGKILL)
}
