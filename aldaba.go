// Package aldaba runs a small box on a customer's site that lets a cloud service use the devices there:
// printers, local services, sensors. It registers the box, keeps one outbound connection, applies its
// configuration, reports its health, updates it safely and runs the operations its adapters allow.
//
// A product's program is a profile, its adapters and a call to Main:
//
//	func main() {
//		aldaba.Main(
//			profile.Profile{ID: "acme", DisplayName: "Acme Box", Stages: []string{"dev", "prod"}},
//			printer.New(),
//		)
//	}
//
// The contract with the server is docs/contract.md.
package aldaba

import (
	"github.com/MauricioLeon54/aldaba/adapter"
	"github.com/MauricioLeon54/aldaba/internal/agent"
	"github.com/MauricioLeon54/aldaba/profile"
)

// Main runs the box and never returns. It is all a product's main function calls.
func Main(product profile.Profile, adapters ...adapter.Adapter) {
	agent.Main(product, adapters...)
}
