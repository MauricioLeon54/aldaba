//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"
)

// prepareConsole has nothing to do on a Unix terminal.
func prepareConsole(int) func() { return func() {} }

// watchWindowSize forwards every SIGWINCH as a window-change request until stop is called.
func watchWindowSize(fd int, resize func(height int, width int) error) (stop func()) {
	changes := make(chan os.Signal, 1)
	signal.Notify(changes, syscall.SIGWINCH)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-changes:
				if width, height, err := term.GetSize(fd); err == nil {
					_ = resize(height, width)
				}
			}
		}
	}()
	return func() {
		signal.Stop(changes)
		close(done)
	}
}
