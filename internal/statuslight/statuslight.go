// Package statuslight drives the light a technician reads on site.
package statuslight

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const LedsRoot = "/sys/class/leds"

type Light interface {
	Show(pattern Pattern)
}

type NoLED struct{}

func (NoLED) Show(Pattern) {}

// sysfsLED drives one /sys/class/leds entry. Blinking is the kernel's timer trigger, so no
// goroutine toggles anything and a hung agent does not freeze the light mid-state.
type sysfsLED struct {
	directory string
	mu        sync.Mutex
	current   *Pattern
}

func (led *sysfsLED) write(name string, value string) {
	// Best effort: a light that cannot be set must never affect the channel.
	_ = os.WriteFile(filepath.Join(led.directory, name), []byte(value), 0o644)
}

func (led *sysfsLED) Show(pattern Pattern) {
	led.mu.Lock()
	defer led.mu.Unlock()
	if led.current != nil && *led.current == pattern {
		return
	}
	led.current = &pattern
	if pattern == Solid {
		led.write("trigger", "none")
		led.write("brightness", readMaxBrightness(led.directory))
		return
	}
	timing := ledTimings[pattern]
	led.write("trigger", "timer")
	led.write("delay_on", strconv.Itoa(timing[0]))
	led.write("delay_off", strconv.Itoa(timing[1]))
}

func readMaxBrightness(directory string) string {
	contents, err := os.ReadFile(filepath.Join(directory, "max_brightness"))
	if err != nil || strings.TrimSpace(string(contents)) == "" {
		return "1"
	}
	return strings.TrimSpace(string(contents))
}

// Find picks the LED to drive: the one named by ALDABA_LED, else the first whose
// function is status/system/run, else the first one. Every other LED is switched off so the box
// shows one signal only. No LED at all (a bench host) means no-op.
func Find(root string, preferred string) Light {
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) == 0 {
		return NoLED{}
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)

	chosen := ""
	if preferred != "" {
		for _, name := range names {
			if name == preferred {
				chosen = name
			}
		}
	}
	for _, function := range []string{":status", ":system", ":run"} {
		for _, name := range names {
			if chosen == "" && strings.HasSuffix(name, function) {
				chosen = name
			}
		}
	}
	if chosen == "" {
		chosen = names[0]
	}
	for _, name := range names {
		if name != chosen {
			other := &sysfsLED{directory: filepath.Join(root, name)}
			other.write("trigger", "none")
			other.write("brightness", "0")
		}
	}
	return &sysfsLED{directory: filepath.Join(root, chosen)}
}
