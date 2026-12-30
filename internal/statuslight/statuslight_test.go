package statuslight

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MauricioLeon54/aldaba/internal/testkit"
)

func fakeLeds(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range names {
		directory := filepath.Join(root, name)
		_ = os.MkdirAll(directory, 0o755)
		for file, contents := range map[string]string{"trigger": "[none] timer", "brightness": "1", "max_brightness": "255", "delay_on": "", "delay_off": ""} {
			_ = os.WriteFile(filepath.Join(directory, file), []byte(contents), 0o644)
		}
	}
	return root
}

func TestFindStatusLEDPrefersTheStatusFunctionAndSilencesTheRest(t *testing.T) {
	root := fakeLeds(t, "blue:run", "white:status")

	led := Find(root, "")

	if chosen, ok := led.(*sysfsLED); !ok || filepath.Base(chosen.directory) != "white:status" {
		t.Fatalf("unexpected LED %+v", led)
	}
	if testkit.ReadString(t, filepath.Join(root, "blue:run", "brightness")) != "0" {
		t.Error("the other LED must be switched off")
	}
	if chosen := Find(root, "blue:run").(*sysfsLED); filepath.Base(chosen.directory) != "blue:run" {
		t.Error("ALDABA_LED must win")
	}
}

func TestFindStatusLEDIsANoOpWithoutLEDs(t *testing.T) {
	if _, ok := Find(filepath.Join(t.TempDir(), "missing"), "").(NoLED); !ok {
		t.Fatal("expected no-op")
	}
}

func TestSysfsLEDWritesTriggers(t *testing.T) {
	root := fakeLeds(t, "white:status")
	led := &sysfsLED{directory: filepath.Join(root, "white:status")}

	led.Show(SlowBlink)
	if testkit.ReadString(t, filepath.Join(led.directory, "trigger")) != "timer" || testkit.ReadString(t, filepath.Join(led.directory, "delay_on")) != "1000" {
		t.Error("slow blink not written")
	}
	led.Show(Solid)
	if testkit.ReadString(t, filepath.Join(led.directory, "trigger")) != "none" || testkit.ReadString(t, filepath.Join(led.directory, "brightness")) != "255" {
		t.Error("solid not written")
	}
	led.Show(FastBlink)
	if testkit.ReadString(t, filepath.Join(led.directory, "delay_off")) != "100" {
		t.Error("fast blink not written")
	}
}
