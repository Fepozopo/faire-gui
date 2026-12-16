package orders

import (
	"bytes"
	"encoding/csv"
	"math"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Fepozopo/faire-gui/faire"
)

const (
	freeCelloCompany = "Example Card Shop"
	paidCelloCompany = "Example Gift Store"
)

// celloOrder returns an order with the given shipping company and items.
// The retailer ID matches a fixture account so tests catch lookups by the wrong field.
func celloOrder(company string, items ...faire.OrderItem) faire.Order {
	return faire.Order{Address: &faire.Address{CompanyName: &company}, RetailerID: faire.Ptr(faire.RetailerID(freeCelloCompany)), Items: items}
}

// loadSampleCelloPolicies loads the fictional test fixture, failing t if it cannot be read or validated.
func loadSampleCelloPolicies(t *testing.T) *CelloPolicies {
	t.Helper()
	// The production loader requires an absolute path even for Go's package-local testdata.
	path, err := filepath.Abs(filepath.Join("testdata", "cello_policies.sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	policies, err := LoadCelloPolicies(path)
	if err != nil {
		t.Fatalf("load sample cello policies at %q: %v", path, err)
	}
	return policies
}

// TestCelloReviewMatchesShippingCompany checks exact normalized matches and exclusions.
func TestCelloReviewMatchesShippingCompany(t *testing.T) {
	policies := loadSampleCelloPolicies(t)
	for _, tc := range []struct {
		company string
		want    int
	}{
		{" \tEXAMPLE  BOOKS  &\n Bindings ", 1},
		{"Example Florals", 1},
		{"Example Floral", 1},
		{"Example  Flora", 0},
		{"Example Stationery", 1},
		{"Unknown Boutique", 0},
		{"Example Card Shop West", 0},
		{"", 0},
	} {
		review := policies.Review([]faire.Order{celloOrder(tc.company)})
		if len(review) != tc.want {
			t.Errorf("company %q: got %d entries, want %d", tc.company, len(review), tc.want)
		}
	}
}

// TestCelloUsuallyOrdersHasNoDefaults verifies that a name-only account gets a reminder without a note or price proposal.
func TestCelloUsuallyOrdersHasNoDefaults(t *testing.T) {
	company := "Example Stationery"
	entries := loadSampleCelloPolicies(t).Review([]faire.Order{celloOrder(company)})
	if len(entries) != 1 || entries[0].Policy != CelloUsuallyOrders || entries[0].Note != "" || entries[0].Lines[0].ProposedPrice != nil {
		t.Fatalf("%s: want optional reminder without a note or price proposal, got %+v", company, entries)
	}
}

// TestCelloReviewSummarizesOrderedUnits checks that all non-CELLO quantities count once and incomplete totals are not reported as complete.
func TestCelloReviewSummarizesOrderedUnits(t *testing.T) {
	policies := loadSampleCelloPolicies(t)
	card := faire.OrderItem{SKU: faire.Ptr("CARD"), Quantity: faire.Ptr(int64(6))}
	box := faire.OrderItem{SKU: faire.Ptr("BOX"), ProductName: faire.Ptr("Boxed set of 10"), Quantity: faire.Ptr(int64(12))}
	cello := faire.OrderItem{SKU: faire.Ptr("CELLO"), Quantity: faire.Ptr(int64(3))}
	for _, tc := range []struct {
		name  string
		items []faire.OrderItem
		units *int64
		lines int
	}{
		{"mixed products and existing cello", []faire.OrderItem{card, box, cello}, faire.Ptr(int64(18)), 2},
		{"only cello", []faire.OrderItem{cello}, faire.Ptr(int64(0)), 0},
		{"no items returned", nil, nil, 0},
		{"missing quantity", []faire.OrderItem{card, {SKU: faire.Ptr("UNKNOWN")}}, nil, 2},
		{"negative quantity", []faire.OrderItem{card, {Quantity: faire.Ptr(int64(-1))}}, nil, 2},
		{"sum overflows", []faire.OrderItem{card, {Quantity: faire.Ptr(int64(math.MaxInt64))}}, nil, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := policies.Review([]faire.Order{celloOrder(freeCelloCompany, tc.items...)})[0]
			var got, want any
			if entry.OrderedUnits != nil {
				got = *entry.OrderedUnits
			}
			if tc.units != nil {
				want = *tc.units
			}
			if entry.NonCelloLines != tc.lines || got != want {
				t.Errorf("got %d lines and %v ordered units, want %d lines and %v units", entry.NonCelloLines, got, tc.lines, want)
			}
		})
	}
}

// TestCelloReviewSuggestsPolicyPrice checks approved new and existing free and paid CSV lines using the price shown in review.
func TestCelloReviewSuggestsPolicyPrice(t *testing.T) {
	policies := loadSampleCelloPolicies(t)
	card := faire.OrderItem{SKU: faire.Ptr("CARD"), Quantity: faire.Ptr(int64(7))}
	cello := faire.OrderItem{SKU: faire.Ptr("CELLO"), Quantity: faire.Ptr(int64(3)), Price: &faire.Money{AmountMinor: faire.Ptr(int64(37))}}
	for _, tc := range []struct {
		name, company string
		items         []faire.OrderItem
		wantPrice     string
	}{
		{"free new", freeCelloCompany, []faire.OrderItem{card}, "0.00"},
		{"free existing", freeCelloCompany, []faire.OrderItem{card, cello}, "0.00"},
		{"paid new", paidCelloCompany, []faire.OrderItem{card}, "0.25"},
		{"paid existing", paidCelloCompany, []faire.OrderItem{card, cello}, "0.37"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := []faire.Order{celloOrder(tc.company, tc.items...)}
			line := policies.Review(source)[0].Lines[0]
			if line.ProposedPrice == nil {
				t.Fatal("expected a price suggestion")
			}
			edit, err := line.ParseEdit("4", FormatCents(*line.ProposedPrice))
			if err != nil {
				t.Fatal(err)
			}
			rows := celloCSVRows(t, "BSC", source, []CelloEdit{edit})
			want := []string{"CELLO", tc.wantPrice, "4"}
			if len(rows) != 2 || !reflect.DeepEqual(rows[1][20:23], want) {
				t.Fatalf("expected card row and manually approved %v, got %v", want, rows)
			}
		})
	}
}

// TestCelloReviewManualCases ensures note-only policies and exceptional orders receive no unsupported price suggestions or data loss.
func TestCelloReviewManualCases(t *testing.T) {
	policies := loadSampleCelloPolicies(t)
	card := faire.OrderItem{SKU: faire.Ptr("CARD"), Quantity: faire.Ptr(int64(2))}
	line := faire.OrderItem{SKU: faire.Ptr("CELLO"), Quantity: faire.Ptr(int64(3)), Price: &faire.Money{AmountMinor: faire.Ptr(int64(42))}}
	for _, tc := range []struct{ company, note string }{
		{"Example Toy Shop", "Confirm packaging with the buyer."},
		{"Example Paper Shop", "Check the order notes before packing."},
	} {
		entries := policies.Review([]faire.Order{celloOrder(tc.company, card, line)})
		if len(entries) != 1 || entries[0].Policy != CelloManual || entries[0].Note != tc.note || entries[0].Lines[0].ProposedPrice != nil {
			t.Errorf("%s: expected manual review with note %q and no proposal, got %+v", tc.company, tc.note, entries)
		}
	}
	missingPrice := line
	missingPrice.Price = &faire.Money{}
	entry := policies.Review([]faire.Order{celloOrder(paidCelloCompany, card, missingPrice)})[0]
	if entry.ManualIssue == "" || entry.Lines[0].ProposedPrice != nil {
		t.Fatalf("missing paid price did not require a decision: %+v", entry)
	}
	if _, err := entry.Lines[0].ParseEdit("2", ""); err == nil {
		t.Fatal("accepted positive quantity without a price")
	}
	second := line
	second.Price = &faire.Money{AmountMinor: faire.Ptr(int64(53))}
	source := []faire.Order{celloOrder(freeCelloCompany, line, card, second)}
	entry = policies.Review(source)[0]
	if len(entry.Lines) != 2 || entry.ManualIssue == "" || entry.Lines[0].ProposedPrice != nil || entry.Lines[1].ProposedPrice != nil {
		t.Fatalf("multiple lines received an automatic change: %+v", entry)
	}
	original := celloCSVRows(t, "BSC", source, nil)
	if len(original) != 3 || original[0][21] != "0.42" || original[2][21] != "0.53" {
		t.Fatalf("untouched lines were consolidated or changed: %+v", original)
	}
	remove, err := entry.Lines[0].ParseEdit("0", "")
	if err != nil {
		t.Fatal(err)
	}
	got := celloCSVRows(t, "BSC", source, []CelloEdit{remove})
	if !reflect.DeepEqual(got, original[1:]) || len(source[0].Items) != 3 {
		t.Fatalf("removal changed another line or the source: %+v", got)
	}
	if got := celloCSVRows(t, "BJP", source, []CelloEdit{remove}); !reflect.DeepEqual(got, celloCSVRows(t, "BJP", source, nil)) {
		t.Fatalf("non-BSC CSV applied an edit: %+v", got)
	}
}

// celloCSVRows writes and reads data-only CSV rows for a test snapshot and approved edits.
func celloCSVRows(t *testing.T, saleSource SalesSource, source []faire.Order, edits []CelloEdit) [][]string {
	t.Helper()
	var out bytes.Buffer
	if err := WriteCSV(&out, saleSource, source, false, edits); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&out).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// TestCelloReviewExportsEditedValues checks the actual CSV fields, exact cents, and immutability of the source order and payout values.
func TestCelloReviewExportsEditedValues(t *testing.T) {
	card := faire.OrderItem{SKU: faire.Ptr("CARD-SKU"), ProductID: faire.Ptr(faire.ProductID("card")), Quantity: faire.Ptr(int64(7)), Price: &faire.Money{AmountMinor: faire.Ptr(int64(234))}}
	cello := faire.OrderItem{SKU: faire.Ptr("CELLO"), Quantity: faire.Ptr(int64(7)), Price: &faire.Money{AmountMinor: faire.Ptr(int64(25))}}
	order := celloOrder(paidCelloCompany, card, cello)
	order.PayoutCosts = &faire.PayoutCosts{TotalPayout: &faire.Money{AmountMinor: faire.Ptr(int64(1134))}, SubtotalAfterBrandDiscounts: &faire.Money{AmountMinor: faire.Ptr(int64(1234))}}
	source := []faire.Order{order}
	line := loadSampleCelloPolicies(t).Review(source)[0].Lines[0]
	for _, invalid := range [][2]string{{"", "0.01"}, {"-1", "0.25"}, {"1.0", "0.25"}, {"9223372036854775808", "0.25"}, {"1", "0.251"}, {"1", "-0.01"}, {"1", "1e2"}, {"1", "."}, {"1", "92233720368547758.08"}} {
		if _, err := line.ParseEdit(invalid[0], invalid[1]); err == nil {
			t.Errorf("unexpectedly accepted quantity %q and price %q", invalid[0], invalid[1])
		}
	}
	edit, err := line.ParseEdit(" 4 ", "92233720368547758.07")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := WriteCSV(&out, "BSC", source, true, []CelloEdit{edit}); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&out).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("got %d CSV rows, err %v, want header and two item rows", len(rows), err)
	}
	for _, tc := range []struct {
		row   []string
		sku   string
		price string
		qty   string
	}{{rows[1], "CARD-SKU", "2.34", "7"}, {rows[2], "CELLO", "92233720368547758.07", "4"}} {
		for name, want := range map[string]string{"item_sku": tc.sku, "item_price": tc.price, "item_quantity": tc.qty, "payout_costs_total_payout": "11.34", "payout_costs_subtotal_after_brand_discounts": "12.34"} {
			for index, header := range rows[0] {
				if header == name && tc.row[index] != want {
					t.Errorf("%s row %s = %q, want %q", tc.sku, name, tc.row[index], want)
				}
			}
		}
	}
	if *source[0].Items[1].Quantity != 7 || *source[0].Items[1].Price.AmountMinor != 25 || *source[0].PayoutCosts.TotalPayout.AmountMinor != 1134 || *source[0].PayoutCosts.SubtotalAfterBrandDiscounts.AmountMinor != 1234 {
		t.Fatal("review changed the original order")
	}
}
