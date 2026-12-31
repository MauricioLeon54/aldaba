package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"strings"

	"github.com/MauricioLeon54/aldaba/profile"
)

const library = "github.com/MauricioLeon54/aldaba"

type newProduct struct {
	id, name, stages, logoPath, color, directory string
}

// create writes the program of a new product, checked before anything is written.
func (tool tool) create(ctx context.Context, asked newProduct) error {
	product := profile.Profile{ID: asked.id, DisplayName: cmp.Or(asked.name, asked.id), Color: asked.color, Stages: strings.Split(asked.stages, ",")}
	if asked.logoPath != "" {
		logo, err := os.ReadFile(asked.logoPath)
		if err != nil {
			return err
		}
		product.Logo = logo
	}
	if err := errors.Join(product.Validate(), checkLogo(product.Logo)); err != nil {
		return err
	}
	program, err := writeProgram(product)
	if err != nil {
		return err
	}
	directory := cmp.Or(asked.directory, product.ServiceName())
	// Only a new folder: nothing that exists is touched.
	if err := os.Mkdir(directory, 0o755); err != nil {
		return err
	}
	files := map[string][]byte{"main.go": program}
	if len(product.Logo) > 0 {
		files["logo.svg"] = product.Logo
	}
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(directory, name), contents, 0o644); err != nil {
			return err
		}
	}
	tool.say("downloading the library")
	for _, arguments := range [][]string{
		{"mod", "init", product.ServiceName()},
		{"get", library + "@latest"},
		{"get", "-tool", library + "/cmd/aldaba@latest"},
		{"mod", "tidy"},
	} {
		if _, err := tool.execute(ctx, call{name: "go", arguments: append([]string{"-C", directory}, arguments...)}); err != nil {
			return err
		}
	}
	tool.say("wrote %s. Next, from that folder:\n  go run . -version\n  go tool aldaba label 02:00:c0:ff:ee:01", directory)
	return nil
}

func writeProgram(product profile.Profile) ([]byte, error) {
	var source strings.Builder
	source.WriteString("// The program of the " + product.DisplayName + ".\npackage main\n\nimport (\n")
	if len(product.Logo) > 0 {
		source.WriteString("_ \"embed\"\n\n")
	}
	fmt.Fprintf(&source, "%q\n%q\n%q\n)\n\n", library, library+"/adapters/printer", library+"/profile")
	if len(product.Logo) > 0 {
		source.WriteString("//go:embed logo.svg\nvar logo []byte\n\n")
	}
	fmt.Fprintf(&source, "func main() {\naldaba.Main(\nprofile.Profile{\n// ID is in every AWS name and file of a box: it cannot change once one is in the field.\nID: %q,\nDisplayName: %q,\n", product.ID, product.DisplayName)
	if len(product.Logo) > 0 {
		source.WriteString("Logo: logo,\n")
	}
	if product.Color != "" {
		fmt.Fprintf(&source, "Color: %q,\n", product.Color)
	}
	fmt.Fprintf(&source, "Stages: %#v,\n},\nprinter.New(),\n)\n}\n", product.Stages)
	return format.Source([]byte(source.String()))
}
