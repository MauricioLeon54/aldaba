// Package version holds the release this program was built as.
package version

// Agent is injected by a product's build with
// -ldflags "-X github.com/MauricioLeon54/aldaba/internal/version.Agent=0.2.0". "dev" marks a local build
// that must never be rolled out.
var Agent = "dev"
