package adapter

import (
	"encoding/json"
	"testing"
)

func TestValidateAdapters(t *testing.T) {
	configure := func(json.RawMessage, Access) (Service, error) { return nil, nil }
	if err := Validate([]Adapter{{Name: "print-tcp", Operations: []string{"print"}, Configure: configure}}); err != nil {
		t.Fatal(err)
	}
	for name, adapters := range map[string][]Adapter{
		"topic wildcard": {{Name: "+", Configure: configure}},
		"no Configure":   {{Name: "printer"}},
		"repeated":       {{Name: "printer", Configure: configure}, {Name: "printer", Configure: configure}},
		"operation":      {{Name: "printer", Operations: []string{"a b"}, Configure: configure}},
	} {
		if Validate(adapters) == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}
