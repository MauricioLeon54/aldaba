//go:build windows

package main

import (
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/term"
)

const windowSizePollInterval = 500 * time.Millisecond

// prepareConsole turns on ANSI escape processing on the console output, which the box's shell
// relies on; Windows Terminal has it on already, the classic console does not.
func prepareConsole(fd int) func() {
	handle := windows.Handle(fd)
	var mode uint32
	if windows.GetConsoleMode(handle, &mode) != nil {
		return func() {}
	}
	_ = windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
	return func() { _ = windows.SetConsoleMode(handle, mode) }
}

// watchWindowSize polls the console size, since Windows has no SIGWINCH, until stop is called.
func watchWindowSize(fd int, resize func(height int, width int) error) (stop func()) {
	lastWidth, lastHeight, _ := term.GetSize(fd)
	ticker := time.NewTicker(windowSizePollInterval)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				width, height, err := term.GetSize(fd)
				if err == nil && (width != lastWidth || height != lastHeight) {
					lastWidth, lastHeight = width, height
					_ = resize(height, width)
				}
			}
		}
	}()
	return func() {
		ticker.Stop()
		close(done)
	}
}
