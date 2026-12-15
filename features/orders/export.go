package orders

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Fepozopo/faire-gui/faire"
)

// SalesSource identifies the sales-source value required by the downstream CSV consumer.
type SalesSource string

// BSCSalesSource identifies the CSV sales source that requires cello review.
const BSCSalesSource SalesSource = "BSC"

// salesSourceByBrandID maps approved Faire brand IDs to their required CSV sales-source values.
var salesSourceByBrandID = map[faire.BrandID]SalesSource{
	"b_wpz8vfrdu5": "21",
	"b_56pfaass":   "ASC",
	"b_22rl4c1962": "BJP",
	"b_9yilp4yy":   BSCSalesSource,
	"b_53p4jwgf6g": "GTG",
	"b_amtnu83oc0": "OAT",
	"b_ukhf47wscj": "SM",
}

// SalesSourceForBrand returns the configured CSV sales source for brandID.
func SalesSourceForBrand(brandID faire.BrandID) (SalesSource, bool) {
	source, found := salesSourceByBrandID[brandID]
	return source, found
}

// CSVHeader defines the stable column order for every exported order CSV file, ending with the discounted subtotal and shipping service.
var CSVHeader = []string{
	"id", "display_id", "created_at", "ship_after",
	"address_name", "address_address1", "address_address2", "address_postal_code",
	"address_city", "address_state", "address_state_code", "address_phone_number",
	"address_country", "address_country_code", "address_company_name",
	"is_free_shipping", "brand_discounts_includes_free_shipping", "brand_discounts_discount_percentage",
	"payout_costs_commission_bps", "payout_costs_commission",
	"item_sku", "item_price", "item_quantity", "sale_source", "sales_rep_name", "notes", "payout_costs_total_payout", "free_shipping_reason", "payout_costs_subtotal_after_brand_discounts", "ship_via",
}

// WriteCSV writes one row per exported item and a blank-item row for orders with no exported items.
// saleSource identifies each row, includeHeader controls the first row, and edits are approved BSC cello edits bound to source. Unedited fields use the original Faire data. The result is the first write or flush error.
func WriteCSV(writer io.Writer, saleSource SalesSource, source []faire.Order, includeHeader bool, edits []CelloEdit) error {
	csvWriter := csv.NewWriter(writer)
	if includeHeader {
		if err := csvWriter.Write(CSVHeader); err != nil {
			return err
		}
	}
	var edited map[int]map[int]CelloEdit
	if saleSource == BSCSalesSource && len(edits) > 0 {
		edited = make(map[int]map[int]CelloEdit)
		for _, edit := range edits {
			if edited[edit.orderIndex] == nil {
				edited[edit.orderIndex] = make(map[int]CelloEdit)
			}
			edited[edit.orderIndex][edit.itemIndex] = edit
		}
	}
	for i, order := range source {
		orderEdits := edited[i]
		wroteItem := false
		for index := range order.Items {
			var override *CelloEdit
			if edit, approved := orderEdits[index]; approved {
				if edit.quantity == 0 {
					continue
				}
				override = &edit
			}
			if err := csvWriter.Write(csvRow(order, &order.Items[index], saleSource, override)); err != nil {
				return err
			}
			wroteItem = true
		}
		if edit := orderEdits[newCelloItemIndex]; edit.quantity > 0 {
			if err := csvWriter.Write(csvRow(order, nil, saleSource, &edit)); err != nil {
				return err
			}
			wroteItem = true
		}
		if !wroteItem {
			if err := csvWriter.Write(csvRow(order, nil, saleSource, nil)); err != nil {
				return err
			}
		}
	}
	csvWriter.Flush()
	return csvWriter.Error()
}

// csvRow returns the stable CSV columns for one order and optional item. An approved cello edit supplies only the three item columns.
// Dates, Faire-reported amounts, and shipping service use the same source order regardless of item overrides.
func csvRow(order faire.Order, item *faire.OrderItem, saleSource SalesSource, edit *CelloEdit) []string {
	var sku, price, quantity string
	if edit != nil {
		sku, price, quantity = celloSKU, FormatCents(edit.cents), strconv.FormatInt(edit.quantity, 10)
	} else {
		sku, price, quantity = itemSKU(item), itemPrice(item), itemQuantity(item)
	}
	return []string{
		stringValue(order.ID),
		stringValue(order.DisplayID),
		dateValue(order.CreatedAt),
		dateValue(order.ShipAfter),
		addressValue(order.Address, func(address *faire.Address) *string { return address.Name }),
		addressValue(order.Address, func(address *faire.Address) *string { return address.Address1 }),
		addressValue(order.Address, func(address *faire.Address) *string { return address.Address2 }),
		addressValue(order.Address, func(address *faire.Address) *string { return address.PostalCode }),
		addressValue(order.Address, func(address *faire.Address) *string { return address.City }),
		addressValue(order.Address, func(address *faire.Address) *string { return address.State }),
		addressValue(order.Address, func(address *faire.Address) *string { return address.StateCode }),
		addressValue(order.Address, func(address *faire.Address) *string { return address.PhoneNumber }),
		addressValue(order.Address, func(address *faire.Address) *string { return address.Country }),
		addressValue(order.Address, func(address *faire.Address) *string { return address.CountryCode }),
		addressValue(order.Address, func(address *faire.Address) *string { return address.CompanyName }),
		boolValue(order.IsFreeShipping),
		discountFreeShippingValues(order.BrandDiscounts),
		discountPercentageValues(order.BrandDiscounts),
		payoutCommissionBPS(order.PayoutCosts),
		payoutCommission(order.PayoutCosts),
		sku,
		price,
		quantity,
		string(saleSource),
		stringValue(order.SalesRepName),
		stringValue(order.Notes),
		payoutTotal(order.PayoutCosts),
		stringValue(order.FreeShippingReason),
		payoutSubtotalAfterBrandDiscounts(order.PayoutCosts),
		shipVia(order),
	}
}

// cheapShippingCutoffMinor is the inclusive discounted-subtotal limit in cents.
const cheapShippingCutoffMinor int64 = 100 * 100

// shipVia returns the CSV shipping service for an order, prioritizing Alaska and Hawaii over the discounted subtotal.
// Discounted subtotals of $100 or less qualify for FAIRE - CHEAP; missing amounts default to FAIRE - UPS.
func shipVia(order faire.Order) string {
	if address := order.Address; address != nil {
		stateCode := strings.ToUpper(strings.TrimSpace(stringValue(address.StateCode)))
		state := strings.ToUpper(strings.TrimSpace(stringValue(address.State)))
		if stateCode == "AK" || stateCode == "HI" || state == "ALASKA" || state == "HAWAII" {
			return "FAIRE - USPS"
		}
	}
	if costs := order.PayoutCosts; costs != nil && costs.SubtotalAfterBrandDiscounts != nil && costs.SubtotalAfterBrandDiscounts.AmountMinor != nil && *costs.SubtotalAfterBrandDiscounts.AmountMinor <= cheapShippingCutoffMinor {
		return "FAIRE - CHEAP"
	}
	return "FAIRE - UPS"
}

// addressValue returns a requested address field while keeping missing addresses blank.
func addressValue(address *faire.Address, selectField func(*faire.Address) *string) string {
	if address == nil {
		return ""
	}
	return stringValue(selectField(address))
}

// discountFreeShippingValues joins all present discount values so a multi-discount order loses no data in a single CSV row.
func discountFreeShippingValues(discounts []faire.Discount) string {
	values := make([]string, 0, len(discounts))
	for _, discount := range discounts {
		if discount.IncludesFreeShipping != nil {
			values = append(values, strconv.FormatBool(*discount.IncludesFreeShipping))
		}
	}
	return strings.Join(values, ",")
}

// discountPercentageValues joins all present percentage values so a multi-discount order loses no data in a single CSV row.
func discountPercentageValues(discounts []faire.Discount) string {
	values := make([]string, 0, len(discounts))
	for _, discount := range discounts {
		if discount.DiscountPercentage != nil {
			values = append(values, strconv.FormatFloat(*discount.DiscountPercentage, 'f', -1, 64))
		}
	}
	return strings.Join(values, ",")
}

// payoutCommissionBPS returns Faire's basis-point commission as a percentage with two decimal places.
func payoutCommissionBPS(costs *faire.PayoutCosts) string {
	if costs == nil || costs.CommissionBPS == nil {
		return ""
	}
	return fmt.Sprintf("%.2f", float64(*costs.CommissionBPS)*0.01)
}

// payoutCommission returns Faire's Commission minor amount as a decimal amount with two decimal places.
func payoutCommission(costs *faire.PayoutCosts) string {
	if costs == nil || costs.Commission == nil || costs.Commission.AmountMinor == nil {
		return ""
	}
	return fmt.Sprintf("%.2f", float64(*costs.Commission.AmountMinor)/100.0)
}

// payoutTotal returns Faire's total payout minor amount as a decimal amount with two decimal places.
func payoutTotal(costs *faire.PayoutCosts) string {
	if costs == nil || costs.TotalPayout == nil || costs.TotalPayout.AmountMinor == nil {
		return ""
	}
	return fmt.Sprintf("%.2f", float64(*costs.TotalPayout.AmountMinor)/100.0)
}

// payoutSubtotalAfterBrandDiscounts returns the order's post-discount subtotal in decimal units, or a blank CSV value when unavailable.
func payoutSubtotalAfterBrandDiscounts(costs *faire.PayoutCosts) string {
	if costs == nil || costs.SubtotalAfterBrandDiscounts == nil || costs.SubtotalAfterBrandDiscounts.AmountMinor == nil {
		return ""
	}
	return fmt.Sprintf("%.2f", float64(*costs.SubtotalAfterBrandDiscounts.AmountMinor)/100.0)
}

// itemSKU returns an item's SKU or a blank value for an order without items.
func itemSKU(item *faire.OrderItem) string {
	if item == nil {
		return ""
	}
	return stringValue(item.SKU)
}

// itemPrice returns Faire's Price minor amount as a decimal with two decimal places, retaining the legacy format for unedited rows.
func itemPrice(item *faire.OrderItem) string {
	if item == nil || item.Price == nil || item.Price.AmountMinor == nil {
		return ""
	}
	return fmt.Sprintf("%.2f", float64(*item.Price.AmountMinor)/100.0)
}

// itemQuantity returns an item's quantity or a blank value for an order without items.
func itemQuantity(item *faire.OrderItem) string {
	if item == nil {
		return ""
	}
	return int64Value(item.Quantity)
}

// dateValue converts Faire's RFC 3339 timestamp or date-only value to the established YYYYMMDD CSV format.
// A malformed API date is blanked rather than exported in an inconsistent format.
func dateValue(value *string) string {
	if value == nil || *value == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		parsed, err := time.Parse(layout, *value)
		if err == nil {
			return parsed.Format("20060102")
		}
	}
	return ""
}

// stringValue dereferences a string-like value or returns a blank CSV field.
func stringValue[T ~string](value *T) string {
	if value == nil {
		return ""
	}
	return string(*value)
}

// boolValue formats an optional boolean or returns a blank CSV field.
func boolValue(value *bool) string {
	if value == nil {
		return ""
	}
	return strconv.FormatBool(*value)
}

// int64Value formats an optional integer or returns a blank CSV field.
func int64Value(value *int64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatInt(*value, 10)
}
