package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"encoding/base64"

	"github.com/MauricioLeon54/aldaba/internal/release"
	"github.com/MauricioLeon54/aldaba/profile"
)

// manifest describes one published version. The server reads it to order an update.
type manifest struct {
	Version   string `json:"version"`
	Key       string `json:"key"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
	SizeBytes int    `json:"sizeBytes"`
	GitCommit string `json:"gitCommit"`
	BuiltAt   string `json:"builtAt"`
	Notes     string `json:"notes,omitempty"`
}

func manifestKey(version string) string { return "agent/" + version + "/manifest.json" }

func signingKey(product profile.Profile) string { return "alias/" + product.ServiceName() + "-release" }

func (tool tool) releaseBucket(ctx context.Context, product profile.Profile) (string, error) {
	account, err := tool.text(ctx, "aws", "sts", "get-caller-identity", "--query", "Account", "--output", "text")
	return product.ServiceName() + "-releases-" + account, err
}

func (tool tool) publicKey(ctx context.Context, product profile.Profile) ([]byte, error) {
	encoded, err := tool.text(ctx, "aws", "kms", "get-public-key", "--key-id", signingKey(product), "--query", "PublicKey", "--output", "text")
	if err != nil {
		return nil, err
	}
	der, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errors.New("AWS did not return a public key")
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}

// release publishes a version once. The manifest goes last: whoever sees it finds everything else.
func (tool tool) release(ctx context.Context, version string, notes string) error {
	if !versionPattern.MatchString(version) {
		return fmt.Errorf("version %q must look like 1.2.3", version)
	}
	if changes, err := tool.text(ctx, "git", "status", "--porcelain"); err != nil {
		return err
	} else if changes != "" {
		return errors.New("there are uncommitted changes: a version must come from a commit")
	}
	commit, err := tool.text(ctx, "git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	product, err := tool.readProfile(ctx)
	if err != nil {
		return err
	}
	bucket, err := tool.releaseBucket(ctx, product)
	if err != nil {
		return err
	}
	found, err := tool.text(ctx, "aws", "s3api", "list-objects-v2", "--bucket", bucket, "--prefix", "agent/"+version+"/", "--max-keys", "1", "--query", "KeyCount", "--output", "text")
	if err != nil {
		return err
	}
	if found != "0" {
		return fmt.Errorf("version %s already exists and is never replaced: use a new number", version)
	}

	directory, err := os.MkdirTemp("", "aldaba-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	program := filepath.Join(directory, "program")
	tool.say("building %s %s", product.ServiceName(), version)
	if err := tool.buildForBox(ctx, version, program); err != nil {
		return err
	}
	contents, err := os.ReadFile(program)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(contents)
	digestPath := filepath.Join(directory, "digest")
	if err := os.WriteFile(digestPath, digest[:], 0o600); err != nil {
		return err
	}

	tool.say("signing")
	signature, err := tool.text(ctx, "aws", "kms", "sign", "--key-id", signingKey(product), "--message", "fileb://"+digestPath, "--message-type", "DIGEST", "--signing-algorithm", "ECDSA_SHA_256", "--query", "Signature", "--output", "text")
	if err != nil {
		return err
	}
	published := manifest{Version: version, Key: "agent/" + version + "/" + product.ServiceName() + "-linux-arm64", SHA256: hex.EncodeToString(digest[:]), Signature: signature, SizeBytes: len(contents), GitCommit: commit, BuiltAt: time.Now().UTC().Format(time.RFC3339), Notes: notes}
	keyPEM, err := tool.publicKey(ctx, product)
	if err != nil {
		return err
	}
	// The same check the box makes: a release it would refuse must not be published.
	if err := verifyManifest(published, contents, keyPEM); err != nil {
		return err
	}

	tool.say("publishing to %s", bucket)
	if _, err := tool.text(ctx, "aws", "s3", "cp", "--only-show-errors", program, "s3://"+bucket+"/"+published.Key); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(published, "", "  ")
	if err != nil {
		return err
	}
	manifestPath := filepath.Join(directory, "manifest.json")
	if err := os.WriteFile(manifestPath, encoded, 0o600); err != nil {
		return err
	}
	if _, err := tool.text(ctx, "aws", "s3", "cp", "--only-show-errors", "--content-type", "application/json", manifestPath, "s3://"+bucket+"/"+manifestKey(version)); err != nil {
		return err
	}
	tool.say("published %s %s, sha256 %s", product.ServiceName(), version, published.SHA256)
	return nil
}

func verifyManifest(published manifest, contents []byte, keyPEM []byte) error {
	key, err := release.ParseKey(keyPEM)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(contents)
	return release.Verify(digest[:], published.SHA256, published.Signature, key)
}

// fetchRelease downloads a published version and checks it as a box does.
func (tool tool) fetchRelease(ctx context.Context, product profile.Profile, version string) (contents []byte, keyPEM []byte, err error) {
	bucket, err := tool.releaseBucket(ctx, product)
	if err != nil {
		return nil, nil, err
	}
	encoded, err := tool.execute(ctx, call{name: "aws", arguments: []string{"s3", "cp", "--only-show-errors", "s3://" + bucket + "/" + manifestKey(version), "-"}})
	if err != nil {
		return nil, nil, fmt.Errorf("version %s is not published: %w", version, err)
	}
	var published manifest
	if json.Unmarshal(encoded, &published) != nil || published.Version != version {
		return nil, nil, fmt.Errorf("the manifest of %s is not valid", version)
	}
	if contents, err = tool.execute(ctx, call{name: "aws", arguments: []string{"s3", "cp", "--only-show-errors", "s3://" + bucket + "/" + published.Key, "-"}}); err != nil {
		return nil, nil, err
	}
	if keyPEM, err = tool.publicKey(ctx, product); err != nil {
		return nil, nil, err
	}
	return contents, keyPEM, verifyManifest(published, contents, keyPEM)
}
