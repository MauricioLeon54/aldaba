package release

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
)

func loadKey(path string) (*ecdsa.PublicKey, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := ParseKey(contents)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return key, nil
}

// ParseKey reads the public half of a release signing key.
func ParseKey(contents []byte) (*ecdsa.PublicKey, error) {
	block, _ := pem.Decode(contents)
	if block == nil || block.Type != "PUBLIC KEY" {
		return nil, errors.New("no PEM public key")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("not an ECDSA P-256 key")
	}
	return key, nil
}

// Verify checks the published hash and the KMS signature over that same digest
// (ECDSA_SHA_256, MessageType=DIGEST, DER-encoded). Both must hold: the hash proves the download,
// the signature proves who built it.
func Verify(digest []byte, expectedSHA256Hex string, signatureBase64 string, key *ecdsa.PublicKey) error {
	if !strings.EqualFold(hex.EncodeToString(digest), expectedSHA256Hex) {
		return errors.New("sha256 does not match the release")
	}
	signature, err := base64.StdEncoding.DecodeString(signatureBase64)
	if err != nil {
		return errors.New("signature is not base64")
	}
	if !ecdsa.VerifyASN1(key, digest, signature) {
		return errors.New("signature does not verify against the release key")
	}
	return nil
}
