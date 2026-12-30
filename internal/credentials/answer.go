package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MauricioLeon54/aldaba/adapter"
)

// docs/contract.md §7: credentials for the site's devices, fetched on demand and held in memory only.
const (
	AnswerTimeout             = 30 * time.Second
	maxCredentialsRetryDelay  = 10 * time.Minute
	maxCredentialsAnswerBytes = 8 * 1024
	maxCredentialLength       = 128
	// maxCredentialsRetryShift caps the doubling long before it could overflow a Duration.
	maxCredentialsRetryShift = 8
)

// heldCredentials is one version of the site's credentials, by adapter name. Replaced as a whole.
type heldCredentials struct {
	Version   int64
	byAdapter map[string]*adapter.Credentials
}

type answer struct {
	requestID string
	// held is nil when the server says there are none.
	held *heldCredentials
}

// parseAnswer validates one answer. No error message ever quotes a value from it.
func parseAnswer(payload []byte) (answer, error) {
	if len(payload) > maxCredentialsAnswerBytes {
		return answer{}, fmt.Errorf("credentials answer exceeds %d bytes", maxCredentialsAnswerBytes)
	}
	var raw struct {
		RequestID          string          `json:"requestId"`
		CredentialsVersion int64           `json:"credentialsVersion"`
		Credentials        json.RawMessage `json:"credentials"`
	}
	// The decoder's own message is dropped: a type error could name what it found.
	if json.Unmarshal(payload, &raw) != nil {
		return answer{}, errors.New("credentials answer is not a valid JSON object")
	}
	if raw.RequestID == "" {
		return answer{}, errors.New("credentials answer has no requestId")
	}
	answer := answer{requestID: raw.RequestID}
	if len(raw.Credentials) == 0 {
		return answer, errors.New("credentials answer has no credentials")
	}
	if string(raw.Credentials) == "null" {
		return answer, nil
	}
	if raw.CredentialsVersion < 1 {
		return answer, errors.New("credentials answer credentialsVersion must be a positive integer")
	}
	var byAdapter map[string]struct {
		Username *string `json:"username"`
		Password *string `json:"password"`
	}
	if json.Unmarshal(raw.Credentials, &byAdapter) != nil {
		return answer, errors.New("credentials answer credentials must be an object or null")
	}
	held := &heldCredentials{Version: raw.CredentialsVersion, byAdapter: map[string]*adapter.Credentials{}}
	for name, pair := range byAdapter {
		if err := errors.Join(validateCredential("username", pair.Username), validateCredential("password", pair.Password)); err != nil {
			return answer, err
		}
		held.byAdapter[name] = &adapter.Credentials{Username: *pair.Username, Password: *pair.Password}
	}
	answer.held = held
	return answer, nil
}

func validateCredential(name string, value *string) error {
	if value == nil || *value == "" || !utf8.ValidString(*value) || utf8.RuneCountInString(*value) > maxCredentialLength {
		return fmt.Errorf("credentials answer %s must be 1 to %d characters", name, maxCredentialLength)
	}
	if strings.IndexFunc(*value, unicode.IsControl) >= 0 {
		return fmt.Errorf("credentials answer %s must not contain control characters", name)
	}
	return nil
}
