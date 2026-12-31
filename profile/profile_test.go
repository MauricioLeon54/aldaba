package profile

import (
	"strings"
	"testing"
)

func TestProfileValidate(t *testing.T) {
	valid := Profile{ID: "4acme", DisplayName: "4Acme Box", Banner: "4ACME\n", Stages: []string{"dev"}}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Profile){
		"ID":           func(profile *Profile) { profile.ID = "Acme" },
		"a dash":       func(profile *Profile) { profile.ID = "a-b" },
		"a topic":      func(profile *Profile) { profile.ID = "a/b" },
		"DisplayName":  func(profile *Profile) { profile.DisplayName = " " },
		"two lines":    func(profile *Profile) { profile.DisplayName = "a\nb" },
		"Stages":       func(profile *Profile) { profile.Stages = nil },
		"stage":        func(profile *Profile) { profile.Stages = []string{"#"} },
		"a logo":       func(profile *Profile) { profile.Logo = []byte("\x89PNG") },
		"a huge logo":  func(profile *Profile) { profile.Logo = append([]byte("<svg"), make([]byte, maxLogoBytes)...) },
		"a color":      func(profile *Profile) { profile.Color = `red" onload="x` },
		"wide banner":  func(profile *Profile) { profile.Banner = strings.Repeat("x", 61) },
		"color banner": func(profile *Profile) { profile.Banner = "\x1b[31mred" },
	}
	for name, breakIt := range cases {
		profile := valid
		breakIt(&profile)
		if profile.Validate() == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// Every name one product uses starts with its ID and a separator the ID cannot contain, so no two
// products can meet on a topic, a device or a provisioning template.
func TestTwoProductsNeverShareAName(t *testing.T) {
	names := func(id string) []string {
		profile := Profile{ID: id}
		return []string{profile.ThingName("dev", "0200c0ffee01"), profile.ProvisioningTemplate("dev"), profile.BoxTopic("dev", "t", "telemetry"), profile.AdapterTopic("dev", "11111111-2222-3333-4444-555555555555", "printer", "request")}
	}
	seen := map[string]string{}
	for _, id := range []string{"acme", "globex", "globex2", "4acme"} {
		for _, name := range names(id) {
			if owner := seen[name]; owner != "" || !(strings.HasPrefix(name, id+"-") || strings.HasPrefix(name, id+"/")) {
				t.Errorf("%s of %s is also %q's", name, id, owner)
			}
			seen[name] = id
		}
	}
}
