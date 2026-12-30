package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/logring"
	"github.com/MauricioLeon54/aldaba/internal/release"
	"github.com/MauricioLeon54/aldaba/internal/version"
	"github.com/MauricioLeon54/aldaba/profile"
)

// ProfileFlag makes a program print its profile, for the operator's tool.
const ProfileFlag = "-profile"

// Main runs the box and never returns. It is all a product's main function calls.
func Main(profile profile.Profile, adapters ...adapter.Adapter) {
	if len(os.Args) == 2 && os.Args[1] == release.VersionFlag {
		// How the running agent tests a download before installing it: a program that gets here starts on
		// this box and has a valid profile.
		if err := errors.Join(profile.Validate(), adapter.Validate(adapters)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(release.VersionLine(profile.ServiceName(), version.Agent))
		os.Exit(0)
	}
	if len(os.Args) == 2 && os.Args[1] == ProfileFlag {
		if err := json.NewEncoder(os.Stdout).Encode(profile); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	recentLog := logring.New(recentLogLines)
	logger := slog.New(slog.NewJSONHandler(io.MultiWriter(os.Stdout, recentLog), nil))
	os.Exit(run(profile, adapters, logger, recentLog))
}
