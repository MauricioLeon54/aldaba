// Package command runs the few system programs the box needs, behind an interface tests can replace.
package command

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const commandTimeout = 30 * time.Second

// Runner is every process the agent starts (uci, the network reload, reboot, ip). Behind an
// interface so the decisions around them are testable on a laptop.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (string, error)
}

type System struct{}

func (System) Run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return strings.TrimSpace(string(output)), nil
}
