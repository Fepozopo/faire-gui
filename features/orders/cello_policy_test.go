package orders

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestLoadCelloPoliciesRejectsIncompleteOrAmbiguousFiles verifies bad configuration never yields a usable snapshot.
func TestLoadCelloPoliciesRejectsIncompleteOrAmbiguousFiles(t *testing.T) {
	for _, tc := range []struct {
		name, contents string
	}{
		{"malformed JSON", `{"required_free": [`},
		{"null document", `null`},
		{"missing list", `{"required_paid":[],"manual_review":[],"usually_orders":[]}`},
		{"null list", `{"required_free":null,"required_paid":[],"manual_review":[],"usually_orders":[]}`},
		{"unknown field", `{"required_free":[],"required_paid":[],"manual_review":[],"usually_orders":[],"required_paid_extra":["Shop"]}`},
		{"empty company", `{"required_free":["  "],"required_paid":[],"manual_review":[],"usually_orders":[]}`},
		{"missing manual name", `{"required_free":[],"required_paid":[],"manual_review":[{"note":"Special order"}],"usually_orders":[]}`},
		{"normalized duplicate", `{"required_free":["Some Shop"],"required_paid":[],"manual_review":[],"usually_orders":[" some  SHOP "]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "policies.json")
			if err := os.WriteFile(path, []byte(tc.contents), 0o600); err != nil {
				t.Fatal(err)
			}
			if policies, err := LoadCelloPolicies(path); policies != nil || err == nil {
				t.Fatalf("LoadCelloPolicies(%s) = (%+v, %v), want an error and no rules", tc.contents, policies, err)
			}
		})
	}
}

// TestLoadCelloPoliciesRequiresAnAbsoluteFile checks that URLs, relative paths, and missing files cannot serve as policies.
func TestLoadCelloPoliciesRequiresAnAbsoluteFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.json")
	for _, path := range []string{"https://example.com/policies.json", "policies.json", filepath.Dir(missing), missing} {
		if policies, err := LoadCelloPolicies(path); policies != nil || err == nil || path == missing && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("LoadCelloPolicies(%q) = (%+v, %v), want a file error and no rules", path, policies, err)
		}
	}
}
