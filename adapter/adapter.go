// Package adapter is what a device adapter implements: a closed list of operations, a health check and,
// optionally, events of its own. It depends on nothing else in this module.
package adapter

import (
	"encoding/json"
	"log/slog"
)

// Adapter is one kind of local device a product's box can use. Its operations are a closed list
// compiled into the binary, and its settings (where the device is) come only from the configuration
// the server writes. Nothing in a request can name a host, a port, a path or a URL: adding an adapter
// or an operation is a code change and a signed release, never configuration.
type Adapter struct {
	// Name is the topic segment and the key of the adapter's settings.
	Name string
	// Operations is the closed list. The core rejects any other before the adapter sees it.
	Operations []string
	// Configure validates the settings and returns the service that uses them. It must not touch the
	// network: a configuration is accepted whole or not at all, before anything runs.
	Configure func(settings json.RawMessage, access Access) (Service, error)
}

// Access is what the core lends to an adapter.
type Access struct {
	// Credentials returns the adapter's current credentials, nil while the box holds none. Call it on
	// every use: they can be replaced at any moment. Never store, log or return them.
	Credentials func() *Credentials
	Logger      *slog.Logger
	// DataDir is the adapter's own directory for the current site, on storage that survives a restart.
	// The adapter creates it. The core deletes it when the box leaves the site. Configure must not read
	// it: the previous service may still be using it. Run may.
	DataDir string
}
