package breakglass

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

// The host side of the break-glass shell (docs/contract.md §8.3): a session-only authorized key and a
// dropbear bound to loopback. Nothing here ever listens on the LAN or the WAN.
const (
	// breakGlassListenAddress is where the session's dropbear listens; only the tunnel reaches it.
	breakGlassListenAddress = "127.0.0.1:2222"
	dropbearStartTimeout    = 5 * time.Second
	dropbearStopGrace       = 2 * time.Second
	savedKeysSuffix         = ".aldaba-saved"
)

// dropbearHostKeys are the box's own host keys, in OpenWrt's names, so an operator who has seen the
// box's fingerprint sees the same one through the tunnel.
var dropbearHostKeys = []string{"dropbear_ed25519_host_key", "dropbear_ecdsa_host_key", "dropbear_rsa_host_key"}

// buildDropbearArgs is the session's dropbear command line (dropbear 2020.81+, OpenWrt):
//
//	-F foreground, so the agent owns the process   -E log to stderr (the agent's log)
//	-s no password logins                          -g no password logins for root
//	-j no local port forwarding                    -k no remote port forwarding
//	-p 127.0.0.1:2222 loopback only                -r <host key> each existing host key
//
// -R (generate host keys) only when the box has none. There is deliberately no -a (gateway ports).
// listen must be a loopback address: anything else is refused, never passed to dropbear.
func buildDropbearArgs(listen string, hostKeyDir string) ([]string, error) {
	host, _, err := net.SplitHostPort(listen)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("dropbear must listen on a loopback address, not %q", listen)
	}
	args := []string{"-F", "-E", "-s", "-g", "-j", "-k", "-p", listen}
	hasHostKey := false
	for _, name := range dropbearHostKeys {
		path := filepath.Join(hostKeyDir, name)
		if _, err := os.Stat(path); err == nil {
			args = append(args, "-r", path)
			hasHostKey = true
		}
	}
	if !hasHostKey {
		args = append(args, "-R")
	}
	return args, nil
}
