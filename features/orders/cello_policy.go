package orders

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CelloPolicy describes why an account is flagged for cello review.
type CelloPolicy string

const (
	// CelloRequiredFree is required cello with a default per-piece price of zero.
	CelloRequiredFree CelloPolicy = "Required · free"
	// CelloRequiredPaid is required cello with a paid default for new lines.
	CelloRequiredPaid CelloPolicy = "Required · normally paid"
	// CelloManual is a note-only policy that never initializes an automatic edit.
	CelloManual CelloPolicy = "Manual policy"
	// CelloUsuallyOrders is an optional reminder that keeps the order unchanged by default.
	CelloUsuallyOrders CelloPolicy = "Usually orders cello"
)

// RequiresCello reports whether the account has a required free or paid policy.
func (policy CelloPolicy) RequiresCello() bool {
	return policy == CelloRequiredFree || policy == CelloRequiredPaid
}

// celloAccountPolicy keeps the display note separate from the normalized shipping-company key.
type celloAccountPolicy struct {
	policy CelloPolicy
	note   string
}

// CelloPolicies is a read-only snapshot of the rules for BSC order review, keyed by normalized shipping company.
type CelloPolicies struct {
	accounts map[string]celloAccountPolicy
}

// LoadCelloPolicies reads and validates the policy JSON at an absolute file path.
// It returns a snapshot suitable for concurrent reviews, or an error without partial rules.
func LoadCelloPolicies(path string) (*CelloPolicies, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("choose an absolute file path, not a web link")
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("the path must point to a regular JSON file")
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var data struct {
		Free   []string `json:"required_free"`
		Paid   []string `json:"required_paid"`
		Usual  []string `json:"usually_orders"`
		Manual []struct {
			Name string `json:"name"`
			Note string `json:"note"`
		} `json:"manual_review"`
	}
	// Reject misspelled fields and missing lists rather than silently omitting accounts from review.
	if err := json.Unmarshal(contents, &data, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("decode cello policies: %w", err)
	}
	if data.Free == nil || data.Paid == nil || data.Manual == nil || data.Usual == nil {
		return nil, errors.New("required_free, required_paid, manual_review, and usually_orders must each be JSON arrays (use [] for an empty list)")
	}
	accounts := make(map[string]celloAccountPolicy, len(data.Free)+len(data.Paid)+len(data.Manual)+len(data.Usual))
	// add rejects ambiguous policies rather than letting a later row silently override an account.
	add := func(name string, policy CelloPolicy, note string) error {
		key := normalizeCelloCompany(name)
		if key == "" {
			return fmt.Errorf("empty account name in %s", policy)
		}
		if _, exists := accounts[key]; exists {
			return fmt.Errorf("duplicate cello policy for account %q", name)
		}
		accounts[key] = celloAccountPolicy{policy, note}
		return nil
	}
	for _, group := range []struct {
		names  []string
		policy CelloPolicy
	}{{data.Free, CelloRequiredFree}, {data.Paid, CelloRequiredPaid}, {data.Usual, CelloUsuallyOrders}} {
		for _, name := range group.names {
			if err := add(name, group.policy, ""); err != nil {
				return nil, err
			}
		}
	}
	for _, item := range data.Manual {
		if err := add(item.Name, CelloManual, item.Note); err != nil {
			return nil, err
		}
	}
	return &CelloPolicies{accounts: accounts}, nil
}

// normalizeCelloCompany folds case and whitespace only; spelling and punctuation must match exactly.
func normalizeCelloCompany(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}
