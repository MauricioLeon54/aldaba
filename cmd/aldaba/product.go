package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/MauricioLeon54/aldaba/internal/release"
	"github.com/MauricioLeon54/aldaba/profile"
)

const versionVariable = "github.com/MauricioLeon54/aldaba/internal/version.Agent"

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]{1,32})?$`)

// readProfile builds the program in this folder for this computer and asks it who it is.
func (tool tool) readProfile(ctx context.Context) (profile.Profile, error) {
	directory, err := os.MkdirTemp("", "aldaba-")
	if err != nil {
		return profile.Profile{}, err
	}
	defer os.RemoveAll(directory)
	path := filepath.Join(directory, "program")
	if _, err := tool.execute(ctx, call{name: "go", arguments: []string{"build", "-o", path, "."}}); err != nil {
		return profile.Profile{}, fmt.Errorf("this folder has no box program: %w", err)
	}
	output, err := tool.execute(ctx, call{name: path, arguments: []string{"-profile"}})
	if err != nil {
		return profile.Profile{}, fmt.Errorf("this program did not say its profile, is it a box? %w", err)
	}
	var product profile.Profile
	if json.Unmarshal(output, &product) != nil {
		return profile.Profile{}, errors.New("this program did not say its profile, is it a box?")
	}
	return product, product.Validate()
}

func (tool tool) readProfileFor(ctx context.Context, stage string, version string) (profile.Profile, error) {
	if !versionPattern.MatchString(version) {
		return profile.Profile{}, fmt.Errorf("version %q must look like 1.2.3", version)
	}
	product, err := tool.readProfile(ctx)
	if err != nil {
		return product, err
	}
	if !slices.Contains(product.Stages, stage) {
		return product, fmt.Errorf("%s has no stage %q, only %s", product.DisplayName, stage, strings.Join(product.Stages, ", "))
	}
	return product, nil
}

// buildForBox compiles the program for the box, checked to be small enough for an update.
func (tool tool) buildForBox(ctx context.Context, version string, path string) error {
	_, err := tool.execute(ctx, call{
		name:        "go",
		arguments:   []string{"build", "-trimpath", "-ldflags", "-s -w -X " + versionVariable + "=" + version, "-o", path, "."},
		environment: []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=arm64"},
	})
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() > release.MaxReleaseBytes {
		return fmt.Errorf("the program is %d bytes and a box takes at most %d", info.Size(), release.MaxReleaseBytes)
	}
	return nil
}
