package main

import (
	"bytes"
	"regexp"
	"testing"
)

// A missing static button stops script initialization before the access check.
func TestDashboardButtonBindings(t *testing.T) {
	bindings := regexp.MustCompile(`\$\('([^']+)'\)\.on[a-z]+\s*=`)
	for _, m := range bindings.FindAllSubmatch(script, -1) {
		if !bytes.Contains(page, []byte(`id="`+string(m[1])+`"`)) {
			t.Errorf("missing dashboard control %s", m[1])
		}
	}
}
