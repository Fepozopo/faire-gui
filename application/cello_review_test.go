package application

import (
	"encoding/csv"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/Fepozopo/faire-gui/faire"
	"github.com/Fepozopo/faire-gui/features/orders"
)

// TestCelloCSVExportReview exercises each CSV scope with external rules and no catalog requests.
// Confirmation applies edits only to the CSV, while blocking and cancellation write nothing.
func TestCelloCSVExportReview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared policies.json")
	const fixture = `{
		"required_free": ["MILK"], "required_paid": ["Open House"],
		"manual_review": [{"name":"Custom Account", "note":"Ship separately."}],
		"usually_orders": ["Banter Bookshop", "Pen Pals Stationery"]
	}`
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := orders.LoadCelloPolicies(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, brand, company     string
		kind                     orderExportKind
		review, cancel, pdf, raw bool
		includeBox, noCello      bool
		unconfigured, blocked    bool
		wantQuantity, wantPrice  string
		wantStatus               string
	}{
		{name: "cancel New", brand: "b_9yilp4yy", company: "MILK", kind: orderExportNew, review: true, cancel: true, pdf: true, raw: true},
		{name: "approve Backordered after entering quantity with PDF", brand: "b_9yilp4yy", company: "Open House", kind: orderExportBackordered, review: true, pdf: true, raw: true, includeBox: true, wantQuantity: "5", wantPrice: "0.42"},
		{name: "approve Selected manual account without edits", brand: "b_9yilp4yy", company: "Custom Account", kind: orderExportSelected, review: true, wantQuantity: "3", wantPrice: "0.29"},
		{name: "approve Selected and remove existing line", brand: "b_9yilp4yy", company: "MILK", kind: orderExportSelected, review: true, raw: true},
		{name: "usual account with cello keeps the original line", brand: "b_9yilp4yy", company: "Banter Bookshop", kind: orderExportNew, review: true, wantQuantity: "3", wantPrice: "0.29", wantStatus: "CELLO on this order."},
		{name: "usual account without cello keeps the order unchanged", brand: "b_9yilp4yy", company: "Pen Pals Stationery", kind: orderExportSelected, review: true, noCello: true, wantStatus: "No CELLO ordered. Consider checking with the customer."},
		{name: "unmatched BSC bypasses review", brand: "b_9yilp4yy", company: "Floral Inspiratio", kind: orderExportNew, wantQuantity: "3", wantPrice: "0.29"},
		{name: "BSC without a policy file is blocked", brand: "b_9yilp4yy", company: "MILK", kind: orderExportNew, unconfigured: true, blocked: true, pdf: true, raw: true},
		{name: "other brand does not require a policy file", brand: "b_22rl4c1962", company: "MILK", kind: orderExportSelected, unconfigured: true, wantQuantity: "3", wantPrice: "0.29"},
		{name: "other brand ignores loaded policy", brand: "b_22rl4c1962", company: "MILK", kind: orderExportSelected, wantQuantity: "3", wantPrice: "0.29"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			downloads := filepath.Join(home, "Downloads")
			pdf := packingSlipTestPDF(t)
			state := faire.OrderStateNew
			if tc.kind == orderExportBackordered {
				state = faire.OrderStateBackordered
			}
			order := faire.Order{ID: faire.Ptr(faire.OrderID("bo_review")), DisplayID: faire.Ptr("REVIEW"), State: &state,
				Address: &faire.Address{CompanyName: &tc.company},
				Items: []faire.OrderItem{
					{SKU: faire.Ptr("CARD"), ProductID: faire.Ptr(faire.ProductID("p_card")), Quantity: faire.Ptr(int64(6))},
				},
			}
			if !tc.noCello {
				order.Items = append(order.Items, faire.OrderItem{SKU: faire.Ptr("CELLO"), Quantity: faire.Ptr(int64(3)), Price: &faire.Money{AmountMinor: faire.Ptr(int64(29))}})
			}
			if tc.includeBox {
				order.Items = append(order.Items, faire.OrderItem{SKU: faire.Ptr("BOX"), Quantity: faire.Ptr(int64(3))})
			}
			pdfRequests := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				var response any
				if tc.blocked && r.URL.Path != "/brands/profile" {
					t.Errorf("blocked export requested %q", r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				switch r.URL.Path {
				case "/brands/profile":
					response = faire.BrandProfile{BrandID: faire.Ptr(faire.BrandID(tc.brand))}
				case "/orders":
					if tc.kind == orderExportSelected {
						t.Error("selected export requested list instead of selected detail")
					}
					response = map[string]any{"orders": []faire.Order{order, {State: faire.Ptr(faire.OrderStateDelivered), Address: order.Address}}}
				case "/orders/bo_review":
					if tc.kind != orderExportSelected {
						t.Error("state export requested selected detail instead of list")
					}
					response = order
				case "/orders/bo_review/packing-slip-pdf":
					if !tc.pdf || tc.cancel {
						t.Error("unexpected packing-slip request")
					}
					select {
					case pdfRequests <- struct{}{}:
					default:
						t.Error("duplicate PDF request")
					}
					w.Header().Set("Content-Type", "application/pdf")
					_, _ = w.Write(pdf)
					return
				default:
					t.Errorf("unexpected path %q", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if err := json.NewEncoder(w).Encode(response); err != nil {
					t.Errorf("encode export fixture: %v", err)
				}
			}))
			t.Cleanup(server.Close)
			client, err := faire.NewClient(faire.Config{BaseURL: server.URL, AccessToken: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			ui := newDesktopUI(t.Context(), func() {}, nil, nil, nil, "")
			controller := ui.orders
			controller.exportRequestID = 1
			controller.view.exporting = true
			var policies *orders.CelloPolicies
			if !tc.unconfigured {
				policies = loaded
			}
			controller.exportOrders(1, client, tc.kind, []faire.OrderID{"bo_review"}, orderExportOptions{IncludeHeader: true, IncludeRawJSON: tc.raw, IncludePackingSlips: tc.pdf}, policies)
			controller.drainExportResults()
			if tc.blocked {
				view := &controller.view
				if !view.csvExportBlockedOpen || !strings.Contains(view.state.Status, "Settings") || view.celloReview != nil || view.csvExportCompletedOpen {
					t.Fatalf("want a blocked export with settings guidance, got status %q (blocked: %t)", view.state.Status, view.csvExportBlockedOpen)
				}
				assertDownloadsAbsent(t, downloads)
				return
			}
			if tc.review {
				dialog := controller.view.celloReview
				if dialog == nil || len(dialog.request.entries) != 1 {
					t.Fatal("expected exactly one matched order in the review dialog")
				}
				if tc.wantStatus != "" {
					entry := dialog.request.entries[0]
					if entry.Policy != orders.CelloUsuallyOrders || celloOrderStatus(entry) != tc.wantStatus {
						t.Fatalf("got policy %q and status %q, want optional reminder with status %q", entry.Policy, celloOrderStatus(entry), tc.wantStatus)
					}
				}
				assertDownloadsAbsent(t, downloads)
				if len(pdfRequests) != 0 {
					t.Fatal("requested a Faire PDF before review confirmation")
				}
				if tc.cancel {
					dialog.cancel.Click()
					drawCelloReviewFrame(ui)
					if controller.view.exporting || controller.view.celloReview != nil || controller.view.csvExportCompletedOpen {
						t.Fatal("cancel did not return to Orders without export completion")
					}
					assertDownloadsAbsent(t, downloads)
					return
				}
				switch tc.company {
				case "Open House":
					if got := celloOrderQuantityLabel(dialog.request.entries[0]); got != "Units: 9 · Lines: 2" {
						t.Fatalf("review summary = %q, want nine units on two non-CELLO lines", got)
					}
					input := &dialog.inputs[0][0]
					dialog.confirm.Click()
					drawCelloReviewFrame(ui)
					if controller.view.celloReview == nil || dialog.problem == "" {
						t.Fatal("order summary was treated as a final quantity or no actionable error was shown")
					}
					assertDownloadsAbsent(t, downloads)
					input.quantity.SetText(tc.wantQuantity)
					input.price.SetText("0.42")
				case "MILK":
					dialog.inputs[0][0].quantity.SetText("0")
				}
				dialog.confirm.Click()
				drawCelloReviewFrame(ui)
				controller.workers.Wait()
				controller.drainExportResults()
			}
			view := &controller.view
			files := view.completedExport
			if !view.csvExportCompletedOpen || view.celloReview != nil || files.csv == "" {
				t.Fatalf("expected completed export, got %q", view.state.Status)
			}
			directory := filepath.Join(downloads, files.folder)
			file, err := os.Open(filepath.Join(directory, files.csv))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })
			rows, err := csv.NewReader(file).ReadAll()
			if err != nil || len(rows) < 2 || rows[1][20] != "CARD" || rows[1][22] != "6" {
				t.Fatalf("CSV did not preserve the original card row: %v, %v", rows, err)
			}
			if tc.includeBox {
				if len(rows) != 4 || rows[3][20] != "BOX" || rows[3][22] != "3" {
					t.Fatalf("manual review did not preserve the unrelated box row: %v", rows)
				}
				rows = rows[:3]
			}
			if tc.wantQuantity == "" {
				if len(rows) != 2 {
					t.Fatalf("want no CELLO row, got %v", rows)
				}
			} else if len(rows) != 3 || !reflect.DeepEqual(rows[2][20:23], []string{"CELLO", tc.wantPrice, tc.wantQuantity}) {
				t.Fatalf("want CELLO %s at %s per piece, got %v", tc.wantQuantity, tc.wantPrice, rows)
			}
			jsonPath := filepath.Join(directory, strings.TrimSuffix(files.csv, ".csv")+".json")
			contents, err := os.ReadFile(jsonPath)
			if tc.raw {
				if err != nil {
					t.Fatal(err)
				}
				var raw []json.RawMessage
				if err := json.Unmarshal(contents, &raw); err != nil || len(raw) != 1 {
					t.Fatalf("raw JSON = %s, err = %v; want one API response", contents, err)
				}
				var want any = order
				if tc.kind != orderExportSelected {
					want = map[string]any{"orders": []faire.Order{order, {State: faire.Ptr(faire.OrderStateDelivered), Address: order.Address}}}
				}
				expected, err := json.Marshal(want)
				if err != nil || string(raw[0]) != string(expected) {
					t.Fatalf("raw response = %s, want unedited response %s (err = %v)", raw[0], expected, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("JSON sidecar should be absent when not requested: %v", err)
			}
			if tc.pdf {
				saved, err := os.ReadFile(filepath.Join(directory, "REVIEW.pdf"))
				if len(pdfRequests) != 1 || err != nil || !reflect.DeepEqual(saved, pdf) || files.packingSlips == nil || !files.packingSlips.combined {
					t.Fatalf("expected one unchanged Faire PDF plus the combined PDF: requests=%d, read=%v, summary=%+v", len(pdfRequests), err, files.packingSlips)
				}
			}
		})
	}
}

// drawCelloReviewFrame lays out the real Gio modal after a programmatic button click without opening a desktop window.
func drawCelloReviewFrame(ui *DesktopUI) {
	var ops op.Ops
	ui.layoutCelloReview(layout.Context{Ops: &ops, Constraints: layout.Exact(image.Pt(900, 650)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}})
}

// assertDownloadsAbsent verifies an export has not even created its destination directory.
func assertDownloadsAbsent(t *testing.T, directory string) {
	t.Helper()
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatalf("Downloads exists before export confirmation or after cancellation: %v", err)
	}
}
