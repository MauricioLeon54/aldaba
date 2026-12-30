// Command demobox is a made-up product: the smallest program that proves the core on a bench box. It
// is never installed at a customer's site.
package main

import (
	"net/http"

	"github.com/MauricioLeon54/aldaba"
	"github.com/MauricioLeon54/aldaba/adapters/httprelay"
	"github.com/MauricioLeon54/aldaba/adapters/printer"
	"github.com/MauricioLeon54/aldaba/profile"
)

func main() {
	aldaba.Main(
		profile.Profile{ID: "demo", DisplayName: "Demo Box", Stages: []string{"dev"}},
		httprelay.New("echo", map[string]httprelay.Call{"echo": {Method: http.MethodPost, Path: "/echo"}}),
		printer.New(),
	)
}
