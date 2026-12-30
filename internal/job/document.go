package job

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

// operation is the closed list of docs/contract.md §6. There is no "run this command" operation and
// there will not be one: every new need is a new named operation in a new release.
type operation string

const (
	OperationRestartAgent       operation = "restartAgent"
	OperationReboot             operation = "reboot"
	OperationCheckDevices       operation = "checkDevices"
	OperationCollectDiagnostics operation = "collectDiagnostics"
	OperationUpdateAgent        operation = "updateAgent"
	OperationOpenBreakGlass     operation = "openBreakGlass"
	OperationCloseBreakGlass    operation = "closeBreakGlass"
)

var knownJobOperations = map[operation]bool{
	OperationRestartAgent:       true,
	OperationReboot:             true,
	OperationCheckDevices:       true,
	OperationCollectDiagnostics: true,
	OperationUpdateAgent:        true,
	OperationOpenBreakGlass:     true,
	OperationCloseBreakGlass:    true,
}

type Document struct {
	Operation operation `json:"operation"`
	Version   string    `json:"version"`
	URL       string    `json:"url"`
	SHA256    string    `json:"sha256"`
	Signature string    `json:"signature"`
	// openBreakGlass (docs/contract.md §8): nothing secret, the tunnel token travels on tunnels/notify.
	TunnelID  string `json:"tunnelId"`
	PublicKey string `json:"publicKey"`
	ExpiresAt string `json:"expiresAt"`
}

// ParseDocument validates a document before anything runs. An unknown operation, or an
// updateAgent missing what it needs to be verified, is REJECTED, never guessed at.
func ParseDocument(raw json.RawMessage) (Document, error) {
	var document Document
	if err := json.Unmarshal(raw, &document); err != nil {
		return document, errors.New("job document is not valid JSON")
	}
	if !knownJobOperations[document.Operation] {
		return document, fmt.Errorf("unsupported operation %q", textlimit.Truncate(string(document.Operation), 64))
	}
	if document.Operation != OperationUpdateAgent {
		return document, nil
	}
	switch {
	case !releaseVersionPattern.MatchString(document.Version):
		return document, errors.New("updateAgent needs a version")
	case !strings.HasPrefix(document.URL, "https://"):
		return document, errors.New("updateAgent needs an https url")
	case !sha256HexPattern.MatchString(document.SHA256):
		return document, errors.New("updateAgent needs a hex sha256")
	case document.Signature == "":
		return document, errors.New("updateAgent needs a signature")
	}
	return document, nil
}

var (
	releaseVersionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$`)
	sha256HexPattern      = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)
