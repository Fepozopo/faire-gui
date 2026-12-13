package orders

import (
	_ "embed"
	"encoding/json/v2"
	"strings"

	"github.com/Fepozopo/faire-gui/faire"
)

const bscBrandID faire.BrandID = "b_9yilp4yy"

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

//go:embed cello_policies.json
var celloPolicyJSON []byte

var celloPolicies = loadCelloPolicies()

// loadCelloPolicies returns the bundled rules keyed by normalized shipping company, retaining notes only for manual review.
// Duplicate and empty names are configuration errors.
func loadCelloPolicies() map[string]celloAccountPolicy {
	var data struct {
		Free   []string `json:"required_free"`
		Paid   []string `json:"required_paid"`
		Usual  []string `json:"usually_orders"`
		Manual []struct {
			Name string `json:"name"`
			Note string `json:"note"`
		} `json:"manual_review"`
	}
	if err := json.Unmarshal(celloPolicyJSON, &data); err != nil {
		panic("invalid bundled cello policies: " + err.Error())
	}
	policies := make(map[string]celloAccountPolicy, len(data.Free)+len(data.Paid)+len(data.Manual)+len(data.Usual))
	// Reject ambiguous policies rather than letting a later row silently override an account.
	add := func(name string, policy CelloPolicy, note string) {
		key := normalizeCelloCompany(name)
		if _, exists := policies[key]; exists || key == "" {
			panic("duplicate or empty bundled cello policy name: " + name)
		}
		policies[key] = celloAccountPolicy{policy, note}
	}
	for _, name := range data.Free {
		add(name, CelloRequiredFree, "")
	}
	for _, name := range data.Paid {
		add(name, CelloRequiredPaid, "")
	}
	for _, item := range data.Manual {
		add(item.Name, CelloManual, item.Note)
	}
	for _, name := range data.Usual {
		add(name, CelloUsuallyOrders, "")
	}
	return policies
}

// normalizeCelloCompany folds case and whitespace only; spelling and punctuation must match exactly.
func normalizeCelloCompany(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}
