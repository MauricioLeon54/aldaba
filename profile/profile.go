// Package profile says which product a box belongs to, and names everything after it.
package profile

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Profile is everything that makes a box belong to one product. It is compiled into that product's
// binary: a box can never change product through configuration.
type Profile struct {
	// ID names the product in topics, device names and file paths. It never changes once a box is in
	// the field. Lowercase letters and digits only: the dash separates the parts of a device name, so
	// two products can never produce the same one.
	ID string
	// DisplayName is what people read, such as "Acme Box".
	DisplayName string
	// Banner is the plain ASCII text shown at login. Empty means DisplayName alone.
	Banner string
	// Stages is the closed set of environments. A typo in a box's stage must not open a new one.
	Stages []string
}

var (
	productIDPattern = regexp.MustCompile(`^[a-z0-9]{2,16}$`)
	stagePattern     = regexp.MustCompile(`^[a-z0-9]{2,16}$`)
)

const (
	maxDisplayNameBytes = 40
	maxBannerColumns    = 60
)

// Validate reports the first field that is missing or not acceptable.
func (profile Profile) Validate() error {
	if !productIDPattern.MatchString(profile.ID) {
		return fmt.Errorf("profile ID %q must be 2 to 16 lowercase letters or digits", profile.ID)
	}
	if strings.TrimSpace(profile.DisplayName) == "" || len(profile.DisplayName) > maxDisplayNameBytes || !isPrintable(profile.DisplayName) {
		return fmt.Errorf("profile DisplayName must be 1 to %d printable ASCII characters", maxDisplayNameBytes)
	}
	if len(profile.Stages) == 0 {
		return errors.New("profile Stages must name at least one stage")
	}
	for _, stage := range profile.Stages {
		if !stagePattern.MatchString(stage) {
			return fmt.Errorf("profile stage %q must be 2 to 16 lowercase letters or digits", stage)
		}
	}
	for line := range strings.Lines(profile.Banner) {
		line = strings.TrimSuffix(line, "\n")
		if len(line) > maxBannerColumns || !isPrintable(line) {
			return fmt.Errorf("profile Banner line %q must be plain ASCII, at most %d columns", line, maxBannerColumns)
		}
	}
	return nil
}

func isPrintable(text string) bool {
	return !strings.ContainsFunc(text, func(character rune) bool { return character < 0x20 || character > 0x7e })
}

// HasStage reports whether the product has that environment.
func (profile Profile) HasStage(stage string) bool { return slices.Contains(profile.Stages, stage) }

// LoginBanner is the text shown at login.
func (profile Profile) LoginBanner() string {
	if profile.Banner == "" {
		return "\n  " + profile.DisplayName + "\n\n"
	}
	return strings.TrimRight(profile.Banner, "\n") + "\n\n"
}
