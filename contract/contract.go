// Package contract holds the messages of docs/contract.md as JSON Schema, with one example of each, so
// the box and every server test against the same files.
package contract

import "embed"

//go:embed schema/*.json examples/*.json
var Files embed.FS
