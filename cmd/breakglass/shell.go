package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/term"
)

const (
	sshHandshakeTimeout = 30 * time.Second
	maxKeyFileBytes     = 64 * 1024
)

// console is the operator's terminal. isTerminal is false when stdin or stdout is redirected: the
// shell then runs without a PTY or raw mode, for scripts.
type console struct {
	stdin      io.Reader
	stdout     io.Writer
	stderr     io.Writer
	stdinFd    int
	stdoutFd   int
	isTerminal bool
}

func osConsole() console {
	stdinFd, stdoutFd := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	return console{
		stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr,
		stdinFd: stdinFd, stdoutFd: stdoutFd,
		isTerminal: term.IsTerminal(stdinFd) && term.IsTerminal(stdoutFd),
	}
}

// hostKeyAlias names a box in known_hosts by its serial: every session reaches the box through the
// same in-memory pipe, so the address would be shared by every box.
func hostKeyAlias(serial string) string {
	return "aldaba-box-" + serial
}

func defaultKnownHostsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot find your home directory for ~/.aldaba/known_hosts: %w", err)
	}
	return filepath.Join(home, ".aldaba", "known_hosts"), nil
}

// loadKeyFile reads an OpenSSH private key, asking for its passphrase when it has one.
func loadKeyFile(path string, readPassphrase func() ([]byte, error)) (ssh.Signer, error) {
	pemBytes, err := readBounded(path, maxKeyFileBytes)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(pemBytes)
	var passphraseMissing *ssh.PassphraseMissingError
	if errors.As(err, &passphraseMissing) {
		passphrase, readErr := readPassphrase()
		if readErr != nil {
			return nil, fmt.Errorf("-key %s needs its passphrase: %w", path, readErr)
		}
		signer, err = ssh.ParsePrivateKeyWithPassphrase(pemBytes, passphrase)
	}
	if err != nil {
		return nil, fmt.Errorf("-key %s is not a usable private key (or the passphrase is wrong)", path)
	}
	return signer, nil
}

func promptPassphrase(terminal console) func() ([]byte, error) {
	return func() ([]byte, error) {
		if !term.IsTerminal(terminal.stdinFd) {
			return nil, errors.New("no terminal to ask it on")
		}
		fmt.Fprint(terminal.stderr, "Key passphrase: ")
		passphrase, err := term.ReadPassword(terminal.stdinFd)
		fmt.Fprintln(terminal.stderr)
		return passphrase, err
	}
}

// findPinnedHostKey returns the key known_hosts records for alias, or nil. A file it cannot parse is
// an error: the pin fails closed.
func findPinnedHostKey(path string, alias string) (ssh.PublicKey, error) {
	contents, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for len(contents) > 0 {
		_, hosts, key, _, rest, err := ssh.ParseKnownHosts(contents)
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s is not a known_hosts file: %w", path, err)
		}
		for _, host := range hosts {
			if host == alias {
				return key, nil
			}
		}
		contents = rest
	}
	return nil, nil
}

// pinHostKey records key for alias, in OpenSSH known_hosts format, creating ~/.aldaba as 0700.
func pinHostKey(path string, alias string, key ssh.PublicKey) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	handle, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := handle.Write([]byte(alias + " " + string(ssh.MarshalAuthorizedKey(key)))); err != nil {
		_ = handle.Close()
		return err
	}
	return handle.Close()
}

// pinningHostKeyCallback trusts and records the box's key on first use and refuses any other key
// afterwards (OpenSSH's StrictHostKeyChecking=accept-new under HostKeyAlias).
func pinningHostKeyCallback(path string, serial string, pinned ssh.PublicKey, notices io.Writer) ssh.HostKeyCallback {
	alias := hostKeyAlias(serial)
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if pinned == nil {
			if err := pinHostKey(path, alias, key); err != nil {
				return fmt.Errorf("cannot record the host key in %s: %w", path, err)
			}
			fmt.Fprintf(notices, "First connection to %s: host key pinned: %s\n", serial, ssh.FingerprintSHA256(key))
			return nil
		}
		if bytes.Equal(pinned.Marshal(), key.Marshal()) {
			return nil
		}
		return fmt.Errorf("THE HOST KEY OF BOX %s CHANGED; refusing to connect. "+
			"Got %s, pinned %s in %s (%s). If the box was reflashed on purpose, remove that line and retry.",
			serial, ssh.FingerprintSHA256(key), ssh.FingerprintSHA256(pinned), path, alias)
	}
}

// hostKeyAlgorithms offers only the pinned key's algorithm, so a box with several host keys is
// always checked against the one recorded.
func hostKeyAlgorithms(pinned ssh.PublicKey) []string {
	switch {
	case pinned == nil:
		return nil
	case pinned.Type() == ssh.KeyAlgoRSA:
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	default:
		return []string{pinned.Type()}
	}
}

// runShell logs in as root over conn and runs an interactive shell on terminal. It returns the
// remote shell's exit status; an error means no shell was started.
func runShell(conn net.Conn, signer ssh.Signer, serial string, knownHostsPath string, terminal console) (int, error) {
	pinned, err := findPinnedHostKey(knownHostsPath, hostKeyAlias(serial))
	if err != nil {
		return 1, err
	}
	config := &ssh.ClientConfig{
		User:              "root",
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback:   pinningHostKeyCallback(knownHostsPath, serial, pinned, terminal.stderr),
		HostKeyAlgorithms: hostKeyAlgorithms(pinned),
	}
	_ = conn.SetDeadline(time.Now().Add(sshHandshakeTimeout))
	clientConn, channels, requests, err := ssh.NewClientConn(conn, hostKeyAlias(serial), config)
	if err != nil {
		_ = conn.Close()
		return 1, err
	}
	_ = conn.SetDeadline(time.Time{})
	client := ssh.NewClient(clientConn, channels, requests)
	defer client.Close()
	shell, err := client.NewSession()
	if err != nil {
		return 1, err
	}
	defer shell.Close()
	shell.Stdin, shell.Stdout, shell.Stderr = terminal.stdin, terminal.stdout, terminal.stderr
	if terminal.isTerminal {
		restore, err := startTerminal(shell, terminal)
		if err != nil {
			return 1, err
		}
		defer restore()
	}
	if err := shell.Shell(); err != nil {
		return 1, err
	}
	return exitStatus(shell.Wait(), terminal.stderr), nil
}

// startTerminal requests a PTY at the current window size, puts the local terminal in raw mode and
// forwards resizes. restore undoes all of it.
func startTerminal(shell *ssh.Session, terminal console) (func(), error) {
	width, height, err := term.GetSize(terminal.stdoutFd)
	if err != nil {
		width, height = 80, 24
	}
	modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}
	if err := shell.RequestPty("xterm-256color", height, width, modes); err != nil {
		return nil, err
	}
	restoreConsole := prepareConsole(terminal.stdoutFd)
	state, err := term.MakeRaw(terminal.stdinFd)
	if err != nil {
		restoreConsole()
		return nil, err
	}
	stopWatching := watchWindowSize(terminal.stdoutFd, shell.WindowChange)
	return func() {
		stopWatching()
		_ = term.Restore(terminal.stdinFd, state)
		restoreConsole()
	}, nil
}

// exitStatus is the remote shell's status; a session that ends without one (tunnel closed, session
// expired) is 255, as OpenSSH reports a lost connection.
func exitStatus(err error, notices io.Writer) int {
	var exitErr *ssh.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exitErr) && exitErr.ExitStatus() >= 0:
		return exitErr.ExitStatus()
	default:
		fmt.Fprintln(notices, "\r\nbreakglass: the connection ended without an exit status (tunnel closed or session expired)")
		return 255
	}
}
