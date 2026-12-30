// Command breakglass is the operator's end of a box's break-glass session (docs/contract.md §8.5): it
// connects to an AWS IoT Secure Tunnel in source mode and lands the operator in the box's shell
// through its own SSH client, so nothing else needs installing: no ssh, no key files, no Go.
//
// With the session file the console downloads (it is deleted as soon as it is read):
//
//	breakglass acme-0200c0ffee01-202610012005.breakglass
//	breakglass -key ~/.ssh/id_ed25519 acme-0200c0ffee01-202610012005.breakglass   # session opened with your own key
//
// The flag form, for scripts and own keys:
//
//	breakglass -token "$SOURCE_TOKEN" -region us-east-1 -serial 0200c0ffee01 -key ~/.ssh/id_ed25519 -expires 2026-10-01T20:35:00Z
//
// Without -key and without a file it only serves the tunnel on loopback, for an ssh run by hand:
//
//	breakglass -token "$SOURCE_TOKEN" -region us-east-1 -listen 127.0.0.1:2222
//	ssh -i <private key> -p 2222 root@127.0.0.1
//
// The source token and the private key are never printed or logged. The tunnel accepts one source
// connection per token, so a lost connection means closing the session and opening another.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"regexp"
	"syscall"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/tunnel"

	"golang.org/x/crypto/ssh"
)

const serviceID = "SSH"

// breakglassVersion is injected at build time: -ldflags "-X main.breakglassVersion=0.2.8".
var breakglassVersion = "dev"

var serialPattern = regexp.MustCompile(`^[0-9a-f]{12}$`)

// options are the validated inputs. The token never leaves them except to dial the tunnel. signer
// is nil only in the serve-only flag form.
type options struct {
	token     string
	region    string
	listen    string
	serial    string
	expiresAt time.Time
	signer    ssh.Signer
}

func main() {
	os.Exit(run(os.Args[1:], osConsole(), time.Now))
}

func run(args []string, terminal console, now func() time.Time) int {
	stdout, stderr := terminal.stdout, terminal.stderr
	flags := flag.NewFlagSet("breakglass", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: breakglass [-key <private key>] <session file>\n       breakglass -token <token> [-region r] [-serial s -key k] [-expires t] [-listen addr]")
		flags.PrintDefaults()
	}
	token := flags.String("token", "", "the session's source access token, from the console (flag form)")
	region := flags.String("region", "us-east-1", "the AWS region the tunnel was opened in (flag form)")
	listen := flags.String("listen", "127.0.0.1:2222", "loopback address for a hand-run ssh (flag form without -key)")
	keyPath := flags.String("key", "", "your own OpenSSH private key, when the session was opened with your own public key")
	serial := flags.String("serial", "", "the box's serial (12 lowercase hex), required with -token and -key")
	expires := flags.String("expires", "", "the session's expiresAt (RFC 3339) (flag form)")
	showVersion := flags.Bool("version", false, "print the version and exit")
	sessionPath, err := parseArgs(flags, args)
	if err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, "breakglass", breakglassVersion)
		return 0
	}
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	warn := func(message string) { logger.Warn("breakglass.warning", "message", message) }

	var opts options
	if sessionPath != "" {
		if *token != "" || *serial != "" || *expires != "" {
			logger.Error("breakglass.invalid_flags", "message", "a session file already carries the token, serial and expiry; pass only -key with it")
			return 2
		}
		opts, err = optionsFromSessionFile(sessionPath, *keyPath, terminal, now(), warn)
	} else {
		opts, err = optionsFromFlags(*token, *region, *listen, *keyPath, *serial, *expires, terminal, now())
	}
	if err != nil {
		logger.Error("breakglass.invalid_input", "message", err.Error())
		return 2
	}
	fmt.Fprintln(stdout, buildHeader(opts.serial, opts.expiresAt))
	return connect(opts, terminal, logger)
}

// parseArgs takes flags on either side of the one positional session file.
func parseArgs(flags *flag.FlagSet, args []string) (string, error) {
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	if flags.NArg() == 0 {
		return "", nil
	}
	sessionPath := flags.Arg(0)
	if err := flags.Parse(flags.Args()[1:]); err != nil {
		return "", err
	}
	if flags.NArg() > 0 {
		fmt.Fprintln(flags.Output(), "breakglass takes one session file")
		return "", errors.New("too many arguments")
	}
	return sessionPath, nil
}

// optionsFromSessionFile loads -key (if any) before reading the file, so a bad key never costs the
// file, which is deleted once read.
func optionsFromSessionFile(path string, keyPath string, terminal console, now time.Time, warn func(string)) (options, error) {
	var ownSigner ssh.Signer
	if keyPath != "" {
		var err error
		if ownSigner, err = loadKeyFile(keyPath, promptPassphrase(terminal)); err != nil {
			return options{}, err
		}
	}
	opened, err := readSessionFile(path, now, ownSigner != nil, warn)
	if err != nil {
		return options{}, err
	}
	signer := opened.signer
	if signer == nil {
		signer = ownSigner
	} else if ownSigner != nil {
		warn("the session file carries its own key; -key is ignored")
	}
	return options{token: opened.token, region: opened.region, serial: opened.serial, expiresAt: opened.expiresAt, signer: signer}, nil
}

// optionsFromFlags refuses anything but a loopback listen address: the operator's laptop must not
// become a door into the customer's network. Everything is checked before the
// single-use token is spent.
func optionsFromFlags(token string, region string, listen string, keyPath string, serial string, expires string, terminal console, now time.Time) (options, error) {
	opts := options{token: token, region: region, listen: listen, serial: serial}
	if token == "" {
		return opts, errors.New("-token or a session file is required")
	}
	if !tunnel.ValidRegion(region) {
		return opts, fmt.Errorf("-region %q is not an AWS region name", region)
	}
	host, _, err := net.SplitHostPort(listen)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return opts, fmt.Errorf("-listen must be a loopback address such as 127.0.0.1:2222, not %q", listen)
	}
	if serial != "" && !serialPattern.MatchString(serial) {
		return opts, fmt.Errorf("-serial %q is not 12 lowercase hex digits", serial)
	}
	if expires != "" {
		if opts.expiresAt, err = time.Parse(time.RFC3339, expires); err != nil {
			return opts, fmt.Errorf("-expires %q is not RFC 3339", expires)
		}
		if !now.Before(opts.expiresAt) {
			return opts, fmt.Errorf("the session expired at %s; open a new one", opts.expiresAt.UTC().Format(time.RFC3339))
		}
	}
	if keyPath != "" {
		if serial == "" {
			return opts, errors.New("-key needs -serial, to pin the box's host key")
		}
		if opts.signer, err = loadKeyFile(keyPath, promptPassphrase(terminal)); err != nil {
			return opts, err
		}
	}
	return opts, nil
}

// connect dials the tunnel and either lands the operator in the box's shell or, without a key,
// serves the tunnel on loopback for a hand-run ssh.
func connect(opts options, terminal console, logger *slog.Logger) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if opts.signer == nil {
		return serveForManualSSH(ctx, opts, terminal.stdout, logger)
	}
	knownHostsPath, err := defaultKnownHostsPath()
	if err != nil {
		logger.Error("breakglass.known_hosts", "message", err.Error())
		return 1
	}
	endpoint, _ := tunnel.Endpoint(opts.region, tunnel.ModeSource)
	conn, err := tunnel.Dial(ctx, endpoint, opts.token)
	if err != nil {
		logger.Error("breakglass.tunnel_failed", "message", err.Error())
		return 1
	}
	// The SSH client reaches the relay through an in-memory pipe: no local port for another process
	// to take. Only warnings are logged while the terminal is raw.
	listener := tunnel.NewPipeListener()
	relayLogger := slog.New(slog.NewTextHandler(terminal.stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	serveCtx, stopServing := context.WithCancel(ctx)
	defer stopServing()
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = tunnel.ServeSource(serveCtx, conn, serviceID, listener, relayLogger)
		_ = listener.Close() // a tunnel that ends first fails the Dial below, or ends the shell
	}()
	local, err := listener.Dial()
	if err != nil {
		logger.Error("breakglass.tunnel_closed", "message", "the tunnel closed before the shell started")
		return 1
	}
	exitCode, err := runShell(local, opts.signer, opts.serial, knownHostsPath, terminal)
	stopServing()
	<-served
	if err != nil {
		logger.Error("breakglass.ssh_failed", "message", err.Error())
		return 1
	}
	return exitCode
}

func serveForManualSSH(ctx context.Context, opts options, stdout io.Writer, logger *slog.Logger) int {
	// Listen first: a busy port fails before the single-use token is spent.
	listener, err := net.Listen("tcp", opts.listen)
	if err != nil {
		logger.Error("breakglass.listen_failed", "message", err.Error())
		return 1
	}
	defer listener.Close()
	endpoint, _ := tunnel.Endpoint(opts.region, tunnel.ModeSource)
	conn, err := tunnel.Dial(ctx, endpoint, opts.token)
	if err != nil {
		logger.Error("breakglass.tunnel_failed", "message", err.Error())
		return 1
	}
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	fmt.Fprintf(stdout, "Tunnel connected. In another terminal:\n  ssh -i <your private key> -p %s root@%s\nCtrl-C ends it.\n", port, host)
	err = tunnel.ServeSource(ctx, conn, serviceID, listener, logger)
	if ctx.Err() != nil {
		return 0
	}
	logger.Error("breakglass.tunnel_closed", "message", err.Error())
	return 1
}

// buildHeader is the line printed before connecting; serial and expiry are shown when known.
func buildHeader(serial string, expiresAt time.Time) string {
	header := "ALDABA · emergency access"
	if serial != "" {
		header += " · box " + serial
	}
	if !expiresAt.IsZero() {
		header += " · ends " + expiresAt.Local().Format("15:04") + " (" + expiresAt.UTC().Format("15:04") + " UTC)"
	}
	return header
}
