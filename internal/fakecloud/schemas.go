package fakecloud

import (
	"bytes"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/MauricioLeon54/aldaba/contract"
)

// CompileSchemas loads contract/schema by name.
func CompileSchemas(t testing.TB) map[string]*jsonschema.Schema {
	t.Helper()
	entries, err := contract.Files.ReadDir("schema")
	if err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	compiled := map[string]*jsonschema.Schema{}
	for _, entry := range entries {
		raw, _ := contract.Files.ReadFile("schema/" + entry.Name())
		document, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if err := compiler.AddResource(entry.Name(), document); err != nil {
			t.Fatal(err)
		}
		if compiled[strings.TrimSuffix(entry.Name(), ".schema.json")], err = compiler.Compile(entry.Name()); err != nil {
			t.Fatal(err)
		}
	}
	return compiled
}

// Validate checks one message against a schema of the contract.
func Validate(schema *jsonschema.Schema, payload []byte) error {
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(payload))
	if err != nil {
		return err
	}
	return schema.Validate(document)
}
