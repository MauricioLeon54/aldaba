// Package internal_test guards the direction of the dependencies (docs/architecture.md).
package internal_test

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

const module = "github.com/MauricioLeon54/aldaba"

// mayImport is what each layer may import from this module. The longest matching path decides.
var mayImport = map[string][]string{
	"adapter":            {},
	"profile":            {},
	"contract":           {},
	"deploy":             {},
	"adapters":           {"adapter", "internal/atomicfile"},
	"internal":           {"adapter", "profile", "internal"},
	"internal/fakecloud": {"contract", "deploy/aws"},
	"cmd/breakglass":     {"internal/tunnel"},
	"cmd/aldaba":         {"profile", "deploy", "internal/release"},
	"cmd/demobox":        {"", "adapter", "adapters", "profile"},
	"":                   {"adapter", "profile", "internal/agent"},
}

// onlyFor are packages that hold a layer of their own: nobody else may import them.
var onlyFor = map[string]string{"internal/agent": "", "internal/fakecloud": "tests", "internal/testkit": "tests"}

func isUnder(path string, parent string) bool {
	return path == parent || (parent != "" && strings.HasPrefix(path, parent+"/"))
}

func TestDependenciesPointInward(t *testing.T) {
	output, err := exec.Command("go", "list", "-json=ImportPath,Imports", module+"/...").Output()
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	checked := 0
	for decoder.More() {
		var listed struct {
			ImportPath string
			Imports    []string
		}
		if err := decoder.Decode(&listed); err != nil {
			t.Fatal(err)
		}
		path := relative(listed.ImportPath)
		layer := ""
		for candidate := range mayImport {
			if isUnder(path, candidate) && len(candidate) > len(layer) {
				layer = candidate
			}
		}
		if layer == "" && path != "" {
			t.Errorf("%s belongs to no layer: add it to mayImport", path)
		}
		for _, imported := range listed.Imports {
			if !strings.HasPrefix(imported, module) {
				continue
			}
			checked++
			target := relative(imported)
			isAllowed := false
			for _, allowed := range mayImport[layer] {
				isAllowed = isAllowed || isUnder(target, allowed)
			}
			if user, isReserved := onlyFor[target]; isReserved && user != path {
				isAllowed = false
			}
			if !isAllowed {
				t.Errorf("%s must not import %s", path, target)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no import was checked")
	}
}

func relative(importPath string) string {
	return strings.TrimPrefix(strings.TrimPrefix(importPath, module), "/")
}
