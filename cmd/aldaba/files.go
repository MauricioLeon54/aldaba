package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/MauricioLeon54/aldaba/deploy/aws"
	"github.com/MauricioLeon54/aldaba/deploy/openwrt"
	"github.com/MauricioLeon54/aldaba/profile"
)

// boxFile is one file of a prepared box.
type boxFile struct {
	path     string
	mode     int64
	contents []byte
}

// boxFiles is everything a box of this product and stage needs before its first start. It includes the
// registration certificate, so it is secret.
func (tool tool) boxFiles(ctx context.Context, product profile.Profile, stage string, version string) ([]boxFile, error) {
	tool.say("fetching version %s and the %s certificate", version, stage)
	program, keyPEM, err := tool.fetchRelease(ctx, product, version)
	if err != nil {
		return nil, err
	}
	stored, err := tool.execute(ctx, call{name: "aws", arguments: []string{"ssm", "get-parameter", "--name", fmt.Sprintf("/%s/%s/box/claim", product.ID, stage), "--with-decryption", "--query", "Parameter.Value", "--output", "text"}})
	if err != nil {
		return nil, fmt.Errorf("the registration certificate of %s is missing, was create-claim.sh run? %w", stage, err)
	}
	var claim struct{ CertificatePem, PrivateKey string }
	if json.Unmarshal(stored, &claim) != nil || claim.CertificatePem == "" || claim.PrivateKey == "" {
		return nil, errors.New("the stored registration certificate is not valid")
	}
	endpoint, err := tool.text(ctx, "aws", "iot", "describe-endpoint", "--endpoint-type", "iot:Data-ATS", "--query", "endpointAddress", "--output", "text")
	if err != nil {
		return nil, err
	}
	name := product.ServiceName()
	directory := "/etc/" + name + "/"
	return []boxFile{
		{"/usr/bin/" + name, 0o755, program},
		{"/etc/init.d/" + name, 0o755, openwrt.InitScript(name)},
		{directory + "AmazonRootCA1.pem", 0o600, aws.RootCertificate},
		{directory + "release.pub.pem", 0o600, keyPEM},
		{directory + "claim.pem.crt", 0o600, []byte(claim.CertificatePem)},
		{directory + "claim.pem.key", 0o600, []byte(claim.PrivateKey)},
		{directory + "box.env", 0o600, fmt.Appendf(nil, "ALDABA_STAGE=%s\nALDABA_MQTT_URL=mqtts://%s:8883\n", stage, endpoint)},
	}, nil
}
