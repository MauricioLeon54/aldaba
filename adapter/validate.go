package adapter

import (
	"fmt"
	"regexp"
)

var (
	adapterNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)
	operationPattern   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)
)

// Validate checks the adapters a product was built with.
func Validate(adapters []Adapter) error {
	seen := map[string]bool{}
	for _, adapter := range adapters {
		if !adapterNamePattern.MatchString(adapter.Name) || seen[adapter.Name] {
			return fmt.Errorf("adapter name %q is invalid or repeated", adapter.Name)
		}
		seen[adapter.Name] = true
		if adapter.Configure == nil {
			return fmt.Errorf("adapter %s has no Configure", adapter.Name)
		}
		for _, operation := range adapter.Operations {
			if !operationPattern.MatchString(operation) {
				return fmt.Errorf("adapter %s has an invalid operation name %q", adapter.Name, operation)
			}
		}
	}
	return nil
}
