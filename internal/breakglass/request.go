package breakglass

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/MauricioLeon54/aldaba/internal/job"
)

// openRequest is a validated openBreakGlass job document.
type openRequest struct {
	tunnelID  string
	publicKey string
	expiresAt time.Time
}

func validateOpen(document job.Document, now time.Time) (openRequest, error) {
	if !tunnelIDPattern.MatchString(document.TunnelID) {
		return openRequest{}, errors.New("openBreakGlass needs a tunnelId")
	}
	publicKey, err := parseOperatorPublicKey(document.PublicKey)
	if err != nil {
		return openRequest{}, err
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, document.ExpiresAt)
	if err != nil {
		return openRequest{}, errors.New("openBreakGlass needs an ISO-8601 expiresAt")
	}
	if !expiresAt.After(now) {
		return openRequest{}, errors.New("openBreakGlass expiresAt is in the past")
	}
	if expiresAt.Sub(now) > maxBreakGlassDuration {
		return openRequest{}, fmt.Errorf("openBreakGlass expiresAt is more than %s ahead", maxBreakGlassDuration)
	}
	return openRequest{tunnelID: document.TunnelID, publicKey: publicKey, expiresAt: expiresAt}, nil
}

// operatorKeyBlobBytes is the exact wire size of each accepted key type's blob.
var operatorKeyBlobBytes = map[string]int{
	"ssh-ed25519":         4 + len("ssh-ed25519") + 4 + 32,
	"ecdsa-sha2-nistp256": 4 + len("ecdsa-sha2-nistp256") + 4 + len("nistp256") + 4 + 65,
}

// parseOperatorPublicKey accepts one OpenSSH public key line, ssh-ed25519 or ecdsa-sha2-nistp256,
// with no options prefix, and returns it as "type blob" (the comment dropped), so nothing but a
// key can ever reach authorized_keys.
func parseOperatorPublicKey(raw string) (string, error) {
	if raw == "" || len(raw) > maxPublicKeyBytes {
		return "", fmt.Errorf("publicKey must be 1 to %d bytes", maxPublicKeyBytes)
	}
	if strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "", errors.New("publicKey must be one line")
	}
	fields := strings.Fields(raw)
	if len(fields) < 2 {
		return "", errors.New("publicKey must be \"<type> <base64>\"")
	}
	keyType, encoded := fields[0], fields[1]
	wantBlobBytes, isAccepted := operatorKeyBlobBytes[keyType]
	if !isAccepted {
		return "", errors.New("publicKey must be ssh-ed25519 or ecdsa-sha2-nistp256, without options")
	}
	blob, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(blob) != wantBlobBytes {
		return "", errors.New("publicKey is not a valid " + keyType + " key")
	}
	nameLength := binary.BigEndian.Uint32(blob)
	if int(nameLength) != len(keyType) || !bytes.Equal(blob[4:4+nameLength], []byte(keyType)) {
		return "", errors.New("publicKey type does not match its key")
	}
	return keyType + " " + encoded, nil
}
