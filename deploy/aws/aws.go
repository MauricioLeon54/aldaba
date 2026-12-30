// Package aws holds the CloudFormation templates, so the tests run a box under the permissions that
// are really deployed.
package aws

import _ "embed"

//go:embed stage.yml
var StageTemplate string
