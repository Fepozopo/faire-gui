package orders

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Fepozopo/faire-gui/faire"
)

const (
	celloSKU              = "CELLO"
	defaultPaidCelloCents = 25
	newCelloItemIndex     = -1
)

// CelloReviewEntry describes one matched order. OrderedUnits sums all NonCelloLines, not just cards,
// and is nil when the full quantity is unavailable. Lines holds existing CELLO rows or a prospective new one.
type CelloReviewEntry struct {
	Company, OrderLabel string
	Policy              CelloPolicy
	Note                string
	OrderedUnits        *int64
	NonCelloLines       int
	ManualIssue         string
	Lines               []CelloLine
}

// CelloLine is one original or prospective CELLO line. Number is its one-based position among the CELLO lines, or zero for a new line.
// The existing fields report received pieces and per-piece cents. ProposedPrice is an optional policy default; quantity is always entered by the operator.
type CelloLine struct {
	Number                          int
	ExistingQuantity, ExistingPrice *int64
	ProposedPrice                   *int64
	orderIndex, itemIndex           int
}

// ReviewCello returns one entry per policy match for the authenticated brand using only the source orders.
// Order items do not reliably distinguish cards from other products, so this never proposes a final quantity.
func ReviewCello(brandID faire.BrandID, source []faire.Order) []CelloReviewEntry {
	if brandID != bscBrandID {
		return nil
	}
	var entries []CelloReviewEntry
	for index, order := range source {
		company := addressValue(order.Address, func(address *faire.Address) *string { return address.CompanyName })
		policy, matched := celloPolicies[normalizeCelloCompany(company)]
		if !matched {
			continue
		}
		label := stringValue(order.DisplayID)
		if label == "" {
			label = stringValue(order.ID)
		}
		if label == "" {
			label = fmt.Sprintf("Export order %d", index+1)
		}
		entry := CelloReviewEntry{Company: company, OrderLabel: label, Policy: policy.policy, Note: policy.note}
		var units int64
		unitsKnown := len(order.Items) > 0
		for itemIndex, item := range order.Items {
			if stringValue(item.SKU) == celloSKU {
				line := CelloLine{Number: len(entry.Lines) + 1, ExistingQuantity: item.Quantity, orderIndex: index, itemIndex: itemIndex}
				if item.Price != nil {
					line.ExistingPrice = item.Price.AmountMinor
				}
				entry.Lines = append(entry.Lines, line)
				continue
			}
			entry.NonCelloLines++
			if item.Quantity == nil || *item.Quantity < 0 || *item.Quantity > math.MaxInt64-units {
				// A partial total could be mistaken for the complete ordered-unit count.
				unitsKnown = false
			} else {
				units += *item.Quantity
			}
		}
		if unitsKnown {
			entry.OrderedUnits = &units
		}
		if len(entry.Lines) == 0 {
			entry.Lines = []CelloLine{{orderIndex: index, itemIndex: newCelloItemIndex}}
		}
		entry.proposePrice()
		entries = append(entries, entry)
	}
	return entries
}

// proposePrice sets a default for a single required line and flags lines that need separate manual attention.
func (entry *CelloReviewEntry) proposePrice() {
	if len(entry.Lines) > 1 {
		entry.ManualIssue = "Multiple CELLO lines. Review each separately; lines will not be combined."
		return
	}
	if !entry.Policy.RequiresCello() {
		if entry.Policy == CelloManual {
			entry.ManualIssue = "No automatic changes for this account."
		}
		return
	}
	line := &entry.Lines[0]
	switch {
	case entry.Policy == CelloRequiredFree:
		line.ProposedPrice = faire.Ptr(int64(0))
	case line.Number == 0:
		line.ProposedPrice = faire.Ptr(int64(defaultPaidCelloCents))
	case line.ExistingPrice == nil || *line.ExistingPrice < 0:
		entry.ManualIssue = "The existing paid CELLO line has no usable per-piece price. Enter a price or explicitly keep the line as received."
	default:
		line.ProposedPrice = line.ExistingPrice
	}
}

// CelloEdit is a validated quantity and price for exactly one review line in the reviewed export snapshot.
// Omit an edit to keep the original line; an edit whose quantity is zero removes it or leaves a prospective line absent.
type CelloEdit struct {
	orderIndex, itemIndex int
	quantity, cents       int64
}

// ParseEdit validates the final quantity and decimal per-piece price text and binds both to this line.
// Zero needs no valid price because it exports no CELLO row.
func (line CelloLine) ParseEdit(quantity, price string) (CelloEdit, error) {
	pieces, err := strconv.ParseUint(strings.TrimSpace(quantity), 10, 63)
	if err != nil {
		return CelloEdit{}, errors.New("Enter a non-negative whole quantity (0 leaves no CELLO line).")
	}
	edit := CelloEdit{orderIndex: line.orderIndex, itemIndex: line.itemIndex, quantity: int64(pieces)}
	if pieces == 0 {
		return edit, nil
	}
	price = strings.TrimSpace(price)
	dollars, fraction, _ := strings.Cut(price, ".")
	if (dollars == "" && fraction == "") || len(fraction) > 2 {
		return CelloEdit{}, errors.New("Enter a non-negative price per piece with at most two decimal places (e.g. 0.25).")
	}
	cents, err := strconv.ParseUint(dollars+fraction+strings.Repeat("0", 2-len(fraction)), 10, 63)
	if err != nil {
		return CelloEdit{}, errors.New("Enter a non-negative price per piece with at most two decimal places (e.g. 0.25).")
	}
	edit.cents = int64(cents)
	return edit, nil
}

// FormatCents renders exact integer cents as a decimal with two digits after the point.
func FormatCents(cents int64) string {
	sign := ""
	if cents < 0 {
		sign = "-"
	}
	// Divide before taking the magnitude so even MinInt64 can be formatted without overflow.
	dollars, remainder := cents/100, cents%100
	if cents < 0 {
		dollars, remainder = -dollars, -remainder
	}
	return fmt.Sprintf("%s%d.%02d", sign, dollars, remainder)
}
