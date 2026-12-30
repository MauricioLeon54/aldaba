package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// call is one program to run. Secrets go in input, never in arguments: other users of the computer can
// read a program's arguments.
type call struct {
	name        string
	arguments   []string
	environment []string
	input       io.Reader
	// isInteractive lets the program ask the person, as ssh does for a password.
	isInteractive bool
}

func executeCommand(ctx context.Context, call call) ([]byte, error) {
	command := exec.CommandContext(ctx, call.name, call.arguments...)
	command.Env = append(os.Environ(), call.environment...)
	command.Stdin = call.input
	var problems bytes.Buffer
	command.Stderr = &problems
	if call.isInteractive {
		command.Stderr = io.MultiWriter(os.Stderr, &problems)
		if call.input == nil {
			command.Stdin = os.Stdin
		}
	}
	output, err := command.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("%s is not installed", call.name)
	}
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", call.name, firstArgument(call.arguments), err, strings.TrimSpace(problems.String()))
	}
	return output, nil
}

func firstArgument(arguments []string) string {
	if len(arguments) == 0 {
		return ""
	}
	return arguments[0]
}

func (tool tool) text(ctx context.Context, name string, arguments ...string) (string, error) {
	output, err := tool.execute(ctx, call{name: name, arguments: arguments})
	return strings.TrimSpace(string(output)), err
}
