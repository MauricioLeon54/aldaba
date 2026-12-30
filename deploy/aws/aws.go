// Package aws holds the CloudFormation templates, so the tests run a box under the permissions that
// are really deployed, and the public certificate a box checks AWS with.
package aws

import _ "embed"

//go:embed stage.yml
var StageTemplate string

//go:embed AmazonRootCA1.pem
var RootCertificate []byte
