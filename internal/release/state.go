package release

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/MauricioLeon54/aldaba/internal/atomicfile"
)

// UpdateState is update-state.json: what the start-up guard needs to know
// across restarts. jobId, version and attempts are docs/contract.md §6; rolledBack and reason carry the
// outcome to the previous binary so it can report FAILED once it reconnects.
type UpdateState struct {
	JobID      string `json:"jobId"`
	Version    string `json:"version"`
	Attempts   int    `json:"attempts"`
	RolledBack bool   `json:"rolledBack,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func readUpdateState(path string) (*UpdateState, error) {
	contents, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var state UpdateState
	if err := json.Unmarshal(contents, &state); err != nil {
		return nil, fmt.Errorf("update state %s: %w", path, err)
	}
	return &state, nil
}

func writeUpdateState(path string, state UpdateState) error {
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, encoded, 0o600)
}
