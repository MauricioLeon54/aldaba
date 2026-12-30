package main

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/MauricioLeon54/aldaba/internal/tunnel"

	"golang.org/x/crypto/ssh"
)

const (
	sessionFormat       = 1
	maxSessionFileBytes = 16 * 1024
	// maxTokenBytes matches the tunnel's own limit, so a bad file is refused before any dial.
	maxTokenBytes = 3 * 1024
)

// sessionFile is the `.breakglass` file the console builds in the browser (docs/contract.md §8.5). It is
// the only place the source token and the private key exist together.
type sessionFile struct {
	Format            int    `json:"format"`
	Serial            string `json:"serial"`
	Region            string `json:"region"`
	ExpiresAt         string `json:"expiresAt"`
	SourceAccessToken string `json:"sourceAccessToken"`
	PrivateKeyPkcs8   string `json:"privateKeyPkcs8,omitempty"`
}

// session is a validated session file. signer is nil when the operator used their own key.
type session struct {
	serial    string
	region    string
	expiresAt time.Time
	token     string
	signer    ssh.Signer
}

// readSessionFile reads path and deletes it once it is known to be a session file, valid or not: it
// holds a live token and maybe a private key. A file that is not a session file (a typo pointing at
// something else) is left alone, and so is one made for the operator's own key when -key is missing,
// so the same file can be run again with -key. A failed delete is a warning, not a reason to strand
// the session.
func readSessionFile(path string, now time.Time, hasOwnKey bool, warn func(string)) (session, error) {
	contents, err := readBounded(path, maxSessionFileBytes)
	if err != nil {
		return session{}, err
	}
	var file sessionFile
	if err := json.Unmarshal(contents, &file); err != nil || file.Format != sessionFormat {
		return session{}, fmt.Errorf("%s is not a session file (format %d); it was left untouched", path, sessionFormat)
	}
	if file.PrivateKeyPkcs8 == "" && !hasOwnKey {
		return session{}, fmt.Errorf("this session was opened with your own key: run breakglass -key <your private key> %s (the file was kept)", path)
	}
	if err := os.Remove(path); err != nil {
		warn(fmt.Sprintf("could not delete the session file %s (%v); delete it yourself, it holds the session's access", path, err))
	}
	return validateSessionFile(file, now)
}

func readBounded(path string, maxBytes int64) ([]byte, error) {
	handle, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	defer handle.Close()
	contents, err := io.ReadAll(io.LimitReader(handle, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if int64(len(contents)) > maxBytes {
		return nil, fmt.Errorf("%s is over %d bytes, too large to be what was asked for", path, maxBytes)
	}
	return contents, nil
}

// validateSessionFile never puts the token or the key into an error.
func validateSessionFile(file sessionFile, now time.Time) (session, error) {
	if !serialPattern.MatchString(file.Serial) {
		return session{}, errors.New("the session file's serial is not 12 lowercase hex digits")
	}
	if !tunnel.ValidRegion(file.Region) {
		return session{}, errors.New("the session file's region is not an AWS region name")
	}
	expiresAt, err := time.Parse(time.RFC3339, file.ExpiresAt)
	if err != nil {
		return session{}, errors.New("the session file's expiresAt is not RFC 3339")
	}
	if !now.Before(expiresAt) {
		return session{}, fmt.Errorf("the session expired at %s; open a new one", expiresAt.UTC().Format(time.RFC3339))
	}
	if file.SourceAccessToken == "" || len(file.SourceAccessToken) > maxTokenBytes {
		return session{}, errors.New("the session file's sourceAccessToken is missing or too long")
	}
	opened := session{serial: file.Serial, region: file.Region, expiresAt: expiresAt, token: file.SourceAccessToken}
	if file.PrivateKeyPkcs8 == "" {
		return opened, nil
	}
	if opened.signer, err = parsePkcs8Signer(file.PrivateKeyPkcs8); err != nil {
		return session{}, err
	}
	return opened, nil
}

// parsePkcs8Signer reads the base64 PKCS #8 key the browser exported (WebCrypto Ed25519).
func parsePkcs8Signer(encoded string) (ssh.Signer, error) {
	der, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errors.New("the session file's privateKeyPkcs8 is not base64")
	}
	key, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, errors.New("the session file's privateKeyPkcs8 is not a PKCS #8 private key")
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, errors.New("the session file's private key is not usable for SSH")
	}
	return signer, nil
}
