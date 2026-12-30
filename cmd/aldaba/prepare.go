package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// firstLanAddress is only a start: the site's address comes from the server.
const firstLanAddress = "192.168.8.1"

const supportedModel = "GL-MT2500"

// prepare turns a new box into this product's, over a cable to its LAN port. The lockdown goes last: on
// a box for the field it closes SSH, and nothing listens afterwards.
func (tool tool) prepare(ctx context.Context, stage string, version string, host string, isBench bool) error {
	product, err := tool.readProfileFor(ctx, stage, version)
	if err != nil {
		return err
	}
	files, err := tool.boxFiles(ctx, product, stage, version)
	if err != nil {
		return err
	}
	directory, err := os.MkdirTemp("", "aldaba-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	// New boxes all have the same address and different keys, so the key is remembered for this run only.
	// The cable goes straight to the box.
	options := []string{"-o", "ConnectTimeout=10", "-o", "StrictHostKeyChecking=accept-new", "-o", "UserKnownHostsFile=" + filepath.Join(directory, "hosts"), "-o", "ControlMaster=auto", "-o", "ControlPath=" + filepath.Join(directory, "s"), "-o", "ControlPersist=120"}
	onBox := func(input []byte, script string) (string, error) {
		request := call{name: "ssh", arguments: append(append([]string{}, options...), "root@"+host, script), isInteractive: true, input: bytes.NewReader(input)}
		output, err := tool.execute(ctx, request)
		return strings.TrimSpace(string(output)), err
	}
	defer tool.execute(context.WithoutCancel(ctx), call{name: "ssh", arguments: append(append([]string{}, options...), "-O", "exit", "root@"+host)}) //nolint:errcheck // best effort

	tool.say("connecting to the box at %s (it may ask for its password)", host)
	model, err := onBox(nil, "cat /proc/device-tree/model 2>/dev/null | tr -d '\\0'; true")
	if err != nil {
		return fmt.Errorf("cannot reach the box, is the cable on its LAN port? %w", err)
	}
	if !strings.Contains(model, supportedModel) {
		return fmt.Errorf("this is not a %s but %q, nothing was changed", supportedModel, model)
	}
	serial, err := onBox(nil, "cat /sys/class/net/eth0/address")
	if err != nil {
		return err
	}
	if serial, err = readSerial(serial); err != nil {
		return err
	}

	name := product.ServiceName()
	tool.say("installing %s %s on %s", name, version, serial)
	if _, err := onBox(nil, fmt.Sprintf("[ ! -x /etc/init.d/%[1]s ] || /etc/init.d/%[1]s stop; mkdir -p /etc/%[1]s && chmod 700 /etc/%[1]s", name)); err != nil {
		return err
	}
	for _, file := range files {
		if _, err := onBox(file.contents, fmt.Sprintf("umask 077; cat > %[1]s.new && chmod %[2]o %[1]s.new && mv %[1]s.new %[1]s", file.path, file.mode)); err != nil {
			return fmt.Errorf("%s: %w", file.path, err)
		}
	}
	if said, err := onBox(nil, "/usr/bin/"+name+" -version"); err != nil || said != name+" "+version {
		return fmt.Errorf("the program does not start on the box: %q %w", said, err)
	}
	if _, err := onBox(nil, fmt.Sprintf("/etc/init.d/%[1]s enable && /etc/init.d/%[1]s start", name)); err != nil {
		return err
	}

	tool.say("closing the box")
	if _, err := onBox(networkScript(), "cat > /tmp/box-network.sh"); err != nil {
		return err
	}
	if isBench {
		if _, err := onBox(nil, "ALDABA_BENCH=1 ALDABA_LAN_IP="+firstLanAddress+" sh /tmp/box-network.sh"); err != nil {
			return err
		}
	} else {
		// First only the settings, while there is still a session to report an error. From here on the box
		// is closed at its next start, whatever happens below.
		if _, err := onBox(nil, "ALDABA_FIRST_BOOT=1 ALDABA_LAN_IP="+firstLanAddress+" sh /tmp/box-network.sh"); err != nil {
			return fmt.Errorf("the box is NOT closed: %w", err)
		}
		// Applying them ends this session, so it runs on its own. OpenWrt has no nohup.
		if _, err := onBox(nil, "(trap '' HUP; sleep 1; ALDABA_LAN_IP="+firstLanAddress+" sh /tmp/box-network.sh) </dev/null >/dev/null 2>&1 &"); err != nil {
			return fmt.Errorf("the box is NOT closed: %w", err)
		}
		if err := tool.waitUntilClosed(ctx, host, filepath.Join(directory, "hosts")); err != nil {
			return err
		}
	}
	tool.say("\nReady. Register this serial on your server: %s\nThe box joins by itself when it has internet, before or after you register it.", serial)
	return nil
}

const (
	closeAttempts = 10
	closePause    = 3 * time.Second
)

// waitUntilClosed tries new SSH connections until the box stops answering.
func (tool tool) waitUntilClosed(ctx context.Context, host string, knownHosts string) error {
	for range closeAttempts {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(tool.closePause):
		}
		_, err := tool.execute(ctx, call{name: "ssh", arguments: []string{"-o", "BatchMode=yes", "-o", "ControlPath=none", "-o", "ConnectTimeout=5", "-o", "UserKnownHostsFile=" + knownHosts, "root@" + host, "true"}})
		// A refused login is still an open door.
		if err != nil && !strings.Contains(err.Error(), "Permission denied") {
			return nil
		}
	}
	return errors.New("the box is NOT closed: it still answers SSH. Restart it and check before you install it")
}
