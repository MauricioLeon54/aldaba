// Package testkit has the few helpers several packages' tests share.
package testkit

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/MauricioLeon54/aldaba/profile"
)

const (
	SiteID      = "11111111-2222-3333-4444-555555555555"
	OtherSiteID = "99999999-2222-3333-4444-555555555555"
	Thing       = "demo-dev-box-0200c0ffee01"
)

var Profile = profile.Profile{ID: "demo", DisplayName: "Demo Box", Stages: []string{"dev", "prod"}}

type RecordingRunner struct {
	Commands []string
	Fail     map[string]error
	Outputs  map[string]string
}

func (runner *RecordingRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	command := strings.Join(append([]string{name}, args...), " ")
	runner.Commands = append(runner.Commands, command)
	return runner.Outputs[command], runner.Fail[command]
}

func ReadString(t *testing.T, path string) string {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(contents)
}
