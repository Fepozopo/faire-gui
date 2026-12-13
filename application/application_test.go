package application

import (
	"context"
	"errors"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/layout"

	"github.com/Fepozopo/faire-gui/connections"
	"github.com/Fepozopo/faire-gui/faire"
	"github.com/Fepozopo/faire-gui/features/orders"
	"github.com/Fepozopo/faire-gui/internal/buildinfo"
	"github.com/Fepozopo/faire-gui/internal/ordersstore"
	"github.com/Fepozopo/faire-gui/internal/orderssync"
	"github.com/Fepozopo/faire-gui/updater"
	"github.com/gpdf-dev/gpdf"
)

// TestToggleOrdersTableFullscreen verifies that the table-only view can be entered and exited without reconstructing the Orders controller.
func TestToggleOrdersTableFullscreen(t *testing.T) {
	t.Parallel()

	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.toggleOrdersTableFullscreen()
	if !ui.orders.view.tableFullscreen {
		t.Fatal("table fullscreen = false after first toggle, want true")
	}

	ui.toggleOrdersTableFullscreen()
	if ui.orders.view.tableFullscreen {
		t.Fatal("table fullscreen = true after second toggle, want false")
	}
}

// TestProfileSummaryUsesProfileValues verifies that profile data takes precedence over saved metadata.
func TestProfileSummaryUsesProfileValues(t *testing.T) {
	t.Parallel()

	profile := &faire.BrandProfile{
		BrandID:  faire.Ptr(faire.BrandID("brand-123")),
		Name:     faire.Ptr("Verified Brand"),
		Currency: faire.Ptr("USD"),
		Locale:   faire.Ptr("en-US"),
	}

	got := profileSummary(connections.Connection{
		Label:   "Saved Brand",
		BrandID: faire.BrandID("saved-brand"),
	}, profile)
	want := "Connected to Verified Brand • Brand ID: brand-123 • Currency: USD • Locale: en-US"
	if got != want {
		t.Fatalf("profileSummary() = %q, want %q", got, want)
	}
}

// TestProfileSummaryFallsBackToSavedBrandID verifies that incomplete API profiles preserve useful saved metadata.
func TestProfileSummaryFallsBackToSavedBrandID(t *testing.T) {
	t.Parallel()

	got := profileSummary(connections.Connection{
		Label:   "Saved Brand",
		BrandID: faire.BrandID("saved-brand"),
	}, &faire.BrandProfile{})
	want := "Connected to Saved Brand • Brand ID: saved-brand"
	if got != want {
		t.Fatalf("profileSummary() = %q, want %q", got, want)
	}
}

// TestProfileLoadErrorMessageHidesResponseBodies verifies that user-visible errors never expose API response data.
func TestProfileLoadErrorMessageHidesResponseBodies(t *testing.T) {
	t.Parallel()

	message := profileLoadErrorMessage(&faire.APIError{
		StatusCode: http.StatusInternalServerError,
		Body:       "sensitive response content",
	})
	if strings.Contains(message, "sensitive response content") {
		t.Fatalf("profileLoadErrorMessage() exposed the API response body: %q", message)
	}
	if !strings.Contains(message, "HTTP 500") {
		t.Fatalf("profileLoadErrorMessage() = %q, want HTTP status", message)
	}
}

// TestProfileLoadErrorMessageExplainsCredentialRejection verifies that rejected credentials have an actionable message.
func TestProfileLoadErrorMessageExplainsCredentialRejection(t *testing.T) {
	t.Parallel()

	message := profileLoadErrorMessage(&faire.APIError{StatusCode: http.StatusUnauthorized})
	if !strings.Contains(message, "credentials") {
		t.Fatalf("profileLoadErrorMessage() = %q, want credential guidance", message)
	}
}

// TestNewDesktopUIConfiguresScrollableListsAndMaskedToken verifies persistent Gio controls, including the scrollable orders and detail views, collapsed Settings group, default Orders page without an active connection, and created-at filter required by the desktop screens.
func TestNewDesktopUIConfiguresScrollableListsAndMaskedToken(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")

	if ui.selectedTab != ordersTab {
		t.Fatalf("selected tab = %d, want Orders tab %d at launch", ui.selectedTab, ordersTab)
	}
	if ui.activeConnectionID != "" || ui.activeConnectionLabel != "" {
		t.Fatalf("active connection = (%q, %q), want no active connection at launch", ui.activeConnectionID, ui.activeConnectionLabel)
	}
	if ui.settingsMenuOpen {
		t.Fatal("Settings submenu is open at launch, want a collapsed group")
	}
	if ui.brandsList.Axis != layout.Vertical || ui.connectionsList.Axis != layout.Vertical || ui.orders.view.list.Axis != layout.Vertical || ui.orders.view.detailList.Axis != layout.Vertical {
		t.Fatalf("list axes = (%d, %d, %d, %d), want all vertical", ui.brandsList.Axis, ui.connectionsList.Axis, ui.orders.view.list.Axis, ui.orders.view.detailList.Axis)
	}
	if !ui.accessTokenEditor.SingleLine || ui.accessTokenEditor.Mask != '•' {
		t.Fatalf("access-token editor configuration = {SingleLine:%t Mask:%q}, want single-line bullet mask", ui.accessTokenEditor.SingleLine, ui.accessTokenEditor.Mask)
	}
	if !ui.orders.view.updatedAt.SingleLine || ui.orders.view.updatedAt.Text() == "" || ui.orders.view.state.Query.UpdatedAtMin == "" {
		t.Fatalf("updated-at minimum defaults = {singleLine:%t input:%q timestamp:%q}, want configured 30-day lookback", ui.orders.view.updatedAt.SingleLine, ui.orders.view.updatedAt.Text(), ui.orders.view.state.Query.UpdatedAtMin)
	}
}

// TestOpenTrackingURLUsesInjectedBrowserOpener verifies tracking clicks invoke the browser only for a resolved URL and report a safe failure message.
func TestOpenTrackingURLUsesInjectedBrowserOpener(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	openedURL := ""
	ui.openBrowserURL = func(rawURL string) error {
		openedURL = rawURL
		return nil
	}

	ui.openTrackingURL("https://www.ups.com/track?loc=en_US&tracknum=TRACK-1")
	if openedURL != "https://www.ups.com/track?loc=en_US&tracknum=TRACK-1" {
		t.Fatalf("opened URL = %q", openedURL)
	}
	if ui.orders.view.orderDetailStatus != "" {
		t.Fatalf("order detail status = %q after a successful browser open, want unchanged", ui.orders.view.orderDetailStatus)
	}

	ui.openBrowserURL = func(string) error { return errors.New("browser unavailable") }
	ui.openTrackingURL("https://www.ups.com/track?loc=en_US&tracknum=TRACK-1")
	if ui.orders.view.orderDetailStatus != "Could not open the carrier tracking website." {
		t.Fatalf("order detail status = %q after a failed browser open", ui.orders.view.orderDetailStatus)
	}
}

// TestOpenBrowserURLRejectsNonHTTPSURLs verifies browser dispatch cannot be used with non-HTTPS destinations.
func TestOpenBrowserURLRejectsNonHTTPSURLs(t *testing.T) {
	t.Parallel()

	for _, rawURL := range []string{"", "https://", "http://www.ups.com/track", "file:///tmp/tracking"} {
		if err := openBrowserURL(rawURL); err == nil {
			t.Fatalf("openBrowserURL(%q) succeeded, want validation error", rawURL)
		}
	}
}

// TestNavigationHighlightUsesSettingsSurface verifies selected and hovered sidebar entries share Settings' light-gray surface.
func TestNavigationHighlightUsesSettingsSurface(t *testing.T) {
	t.Parallel()

	want := color.NRGBA{R: 226, G: 231, B: 240, A: 255}
	if got := navigationHighlight(true); got != want {
		t.Fatalf("navigationHighlight(true) = %#v, want %#v", got, want)
	}
	if got := navigationHighlight(false); got != (color.NRGBA{}) {
		t.Fatalf("navigationHighlight(false) = %#v, want transparent", got)
	}
}

// TestUpdateCheckOpensCompatibleReleasePrompt verifies a safe update result opens the startup prompt on the Gio frame goroutine.
func TestUpdateCheckOpensCompatibleReleasePrompt(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	availableVersion, err := updater.ParseVersion("0.2.0")
	if err != nil {
		t.Fatalf("ParseVersion() error = %v", err)
	}
	ui.updateResults <- updateCheckResult{
		available: true,
		update: updater.Update{
			Version: availableVersion,
			Asset:   updater.Asset{Name: "faire-gui_darwin_arm64", URL: "https://example.invalid/asset", Size: 1},
		},
	}

	ui.drainUpdateResults()

	if !ui.updateDialog.open || ui.updateDialog.update.Version.String() != "0.2.0" {
		t.Fatalf("update dialog = %#v, want an open prompt for 0.2.0", ui.updateDialog)
	}
}

// TestManualUpdateCheckReportsUpToDate verifies an explicit no-update result remains visible to the user.
func TestManualUpdateCheckReportsUpToDate(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.updateCheckDialog = updateCheckDialogState{open: true, checking: true}
	ui.updateResults <- updateCheckResult{userInitiated: true}

	ui.drainUpdateResults()

	if !ui.updateCheckDialog.open || ui.updateCheckDialog.checking || ui.updateCheckDialog.title != "You're up to date" {
		t.Fatalf("update-check dialog = %#v, want a completed up-to-date dialog", ui.updateCheckDialog)
	}
	wantMessage := "Version " + buildinfo.Version + " is the latest compatible version."
	if ui.updateCheckDialog.message != wantMessage {
		t.Fatalf("update-check message = %q, want %q", ui.updateCheckDialog.message, wantMessage)
	}
}

// TestManualUpdateCheckReportsFailure verifies an explicit check converts errors into safe retry guidance.
func TestManualUpdateCheckReportsFailure(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.updateCheckDialog = updateCheckDialogState{open: true, checking: true}
	ui.updateResults <- updateCheckResult{userInitiated: true, err: errors.New("network details must remain private")}

	ui.drainUpdateResults()

	if !ui.updateCheckDialog.open || ui.updateCheckDialog.checking || ui.updateCheckDialog.title != "Unable to check for updates" {
		t.Fatalf("update-check dialog = %#v, want a completed failure dialog", ui.updateCheckDialog)
	}
	if strings.Contains(ui.updateCheckDialog.message, "network details") || !strings.Contains(ui.updateCheckDialog.message, "internet connection") {
		t.Fatalf("update-check message = %q, want safe internet-connection guidance", ui.updateCheckDialog.message)
	}
}

// TestUpdateInstallFailureKeepsPromptOpen verifies users can retry after an installation failure without losing the selected update.
func TestUpdateInstallFailureKeepsPromptOpen(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.updateDialog = updateDialogState{open: true, installing: true}
	ui.updateInstallResults <- updateInstallResult{err: errors.New("disk full")}

	ui.drainUpdateInstallResults()

	if !ui.updateDialog.open || ui.updateDialog.installing || !strings.Contains(ui.updateDialog.status, "could not be installed") {
		t.Fatalf("update dialog = %#v, want open retryable failure state", ui.updateDialog)
	}
}

// TestSelectedOrdersLabelReportsCurrentSelectionCount verifies the Orders action bar reflects the active selection.
func TestSelectedOrdersLabelReportsCurrentSelectionCount(t *testing.T) {
	t.Parallel()

	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	if got := ui.selectedOrdersLabel(); got != "0 selected" {
		t.Fatalf("selectedOrdersLabel() = %q, want %q", got, "0 selected")
	}

	ui.orders.view.state.SelectedIDs = map[faire.OrderID]struct{}{
		"order-1": {},
		"order-2": {},
		"order-3": {},
	}
	if got := ui.selectedOrdersLabel(); got != "3 selected" {
		t.Fatalf("selectedOrdersLabel() = %q, want %q", got, "3 selected")
	}
}

// TestOrdersKnownStatesAreAlphabetical verifies the state-picker options follow their displayed label order.
func TestOrdersKnownStatesAreAlphabetical(t *testing.T) {
	t.Parallel()

	got := ordersKnownStates()
	want := []faire.OrderState{
		faire.OrderStateBackordered,
		faire.OrderStateCanceled,
		faire.OrderStateDelivered,
		faire.OrderStateInTransit,
		faire.OrderStateNew,
		faire.OrderStatePendingRetailerConfirmation,
		faire.OrderStatePreTransit,
		faire.OrderStateProcessing,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ordersKnownStates() = %#v, want alphabetical options %#v", got, want)
	}
}

// TestBlockedOrderExportOpensDialog verifies an unmapped brand's export failure is presented prominently.
func TestBlockedOrderExportOpensDialog(t *testing.T) {
	t.Parallel()

	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.orders.exportRequestID = 1
	ui.orders.view.exporting = true
	ui.orders.exportResults <- orderExportResult{
		RequestID: 1,
		Status:    "CSV export is not configured for this connection's Faire brand.",
		Blocked:   true,
	}

	ui.drainOrderExportResults()

	if !ui.orders.view.csvExportBlockedOpen {
		t.Fatal("csvExportBlockedDialogOpen = false, want true")
	}
	if ui.orders.view.exporting || ui.orders.view.state.Status != "CSV export is not configured for this connection's Faire brand." {
		t.Fatalf("export state = {exporting:%t status:%q}, want completed blocking status", ui.orders.view.exporting, ui.orders.view.state.Status)
	}
}

// TestCompletedOrderExportOpensDialog verifies successful exports prominently identify their saved filename.
func TestCompletedOrderExportOpensDialog(t *testing.T) {
	t.Parallel()

	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.orders.exportRequestID = 1
	ui.orders.view.exporting = true
	ui.orders.exportResults <- orderExportResult{
		RequestID: 1,
		Status:    "Exported 1 orders to Downloads as faire-new-orders-20260321142530.csv.",
		Files:     orderExportFiles{csv: "faire-new-orders-20260321142530.csv"},
		Completed: true,
	}

	ui.drainOrderExportResults()

	message := ui.orders.view.completedExport.completionMessage()
	if !ui.orders.view.csvExportCompletedOpen || !strings.Contains(message, "faire-new-orders-20260321142530.csv") {
		t.Fatalf("completed dialog = {open:%t message:%q}, want saved export filename", ui.orders.view.csvExportCompletedOpen, message)
	}
}

// TestDrainOrderExportResultsRejectsStaleRequest verifies an older export completion cannot replace a newer export's in-progress state.
func TestDrainOrderExportResultsRejectsStaleRequest(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.orders.exportRequestID = 2
	ui.orders.view.exporting = true
	ui.orders.view.state.Status = "Exporting orders…"
	ui.orders.exportResults <- orderExportResult{RequestID: 1, Status: "Exported stale orders.", Files: orderExportFiles{csv: "stale.csv"}, Completed: true}

	ui.drainOrderExportResults()

	if !ui.orders.view.exporting || ui.orders.view.csvExportCompletedOpen || ui.orders.view.state.Status != "Exporting orders…" {
		t.Fatalf("stale export result changed current state: %#v", ui.orders.view)
	}
}

// TestDrainOrdersDataActionEventsKeepsUnrelatedActionGuard verifies an inactive completion cannot release the active action's connection-switch guard.
func TestDrainOrdersDataActionEventsKeepsUnrelatedActionGuard(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.activeConnectionID = "connection-a"
	ui.orders.dataActionConnectionID = "connection-a"
	ui.orders.view.state.Loading = true
	ui.orders.dataActionResults <- ordersDataActionEvent{ConnectionID: "connection-b", Status: "Local order data was rebuilt for this connection.", Done: true}

	ui.drainOrdersDataActionEvents()

	if ui.orders.dataActionConnectionID != "connection-a" || !ui.orders.view.state.Loading {
		t.Fatalf("unrelated data event changed active action state: guard=%q loading=%t", ui.orders.dataActionConnectionID, ui.orders.view.state.Loading)
	}
}

// TestExportSalesSourceUsesProfileBrandID verifies exports ignore optional saved metadata and map the authenticated brand profile instead.
func TestExportSalesSourceUsesProfileBrandID(t *testing.T) {
	t.Parallel()

	source, found := exportSalesSource(&faire.BrandProfile{BrandID: faire.Ptr(faire.BrandID("b_56pfaass"))})
	if !found || source != orders.SalesSource("ASC") {
		t.Fatalf("exportSalesSource() = (%q, %t), want (ASC, true)", source, found)
	}
	if source, found := exportSalesSource(&faire.BrandProfile{}); found || source != "" {
		t.Fatalf("exportSalesSource() = (%q, %t), want an unmapped result", source, found)
	}
}

// TestSelectedOrderIDsSortsExportSelection verifies selected-order exports have a deterministic request order.
func TestSelectedOrderIDsSortsExportSelection(t *testing.T) {
	t.Parallel()

	got := selectedOrderIDs(map[faire.OrderID]struct{}{
		"order-3": {},
		"":        {},
		"order-1": {},
	})
	want := []faire.OrderID{"order-1", "order-3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selectedOrderIDs() = %#v, want %#v", got, want)
	}
}

// TestExportOrdersForStateFollowsAllPages verifies state exports request each cursor page and discard unexpected states.
func TestExportOrdersForStateFollowsAllPages(t *testing.T) {
	t.Parallel()

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests++
		if request.URL.Path != "/orders" {
			t.Fatalf("path = %q, want /orders", request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Query().Get("cursor") == "" {
			_, _ = writer.Write([]byte(`{"orders":[{"id":"order-1","state":"NEW"}],"cursor":"page-2"}`))
			return
		}
		_, _ = writer.Write([]byte(`{"orders":[{"id":"order-2","state":"NEW"},{"id":"order-3","state":"BACKORDERED"}]}`))
	}))
	defer server.Close()
	client, err := faire.NewClient(faire.Config{BaseURL: server.URL, AccessToken: "test-token"})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}

	source, err := exportOrdersForState(context.Background(), client.Orders, faire.OrderStateNew)
	if err != nil {
		t.Fatalf("exportOrdersForState() error = %v", err)
	}
	if requests != 2 || len(source) != 2 || *source[0].ID != "order-1" || *source[1].ID != "order-2" {
		t.Fatalf("exported source = %#v after %d requests, want both New orders", source, requests)
	}
}

// TestWriteOrdersCSVCreatesPrivateCSV verifies exports are written atomically to the requested directory.
func TestWriteOrdersCSVCreatesPrivateCSV(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	filename, err := writeOrdersCSV(directory, orderExportNew, orders.SalesSource("ASC"), []faire.Order{{ID: faire.Ptr(faire.OrderID("order-1"))}}, true, nil)
	if err != nil {
		t.Fatalf("writeOrdersCSV() error = %v", err)
	}
	const filenamePrefix = "faire-new-orders-"
	if !strings.HasPrefix(filename, filenamePrefix) || filepath.Ext(filename) != ".csv" {
		t.Fatalf("filename = %q, want timestamped new-order CSV", filename)
	}
	timestamp := strings.TrimSuffix(strings.TrimPrefix(filename, filenamePrefix), ".csv")
	if len(timestamp) != len("20060102150405") || strings.ContainsAny(timestamp, "TZ.") {
		t.Fatalf("filename timestamp = %q, want YYYYMMDDHHMMSS", timestamp)
	}
	contents, err := os.ReadFile(filepath.Join(directory, filename))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.HasPrefix(string(contents), "id,display_id,created_at") {
		t.Fatalf("CSV = %q, want CSV header", contents)
	}
	info, err := os.Stat(filepath.Join(directory, filename))
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("CSV mode = %o, want 600 to keep exports private", got)
	}
}

// packingSlipTestPDF creates a valid single-page PDF for packing-slip export tests.
// t reports fixture-generation failures, and the returned bytes can be served as a Faire packing slip.
func packingSlipTestPDF(t *testing.T) []byte {
	t.Helper()

	document := gpdf.NewDocument()
	document.AddPage()
	data, err := document.Generate()
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	return data
}

// TestDownloadPackingSlipsCreatesCombinedPDF verifies individually named PDFs are retained and merged in export order.
func TestDownloadPackingSlipsCreatesCombinedPDF(t *testing.T) {
	t.Parallel()

	firstPDF := packingSlipTestPDF(t)
	secondPDF := packingSlipTestPDF(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.RawQuery != "" {
			t.Fatalf("query = %q, want no optional timezone", request.URL.RawQuery)
		}
		switch request.URL.Path {
		case "/orders/order-a/packing-slip-pdf":
			writer.Header().Set("Content-Type", "application/pdf")
			_, _ = writer.Write(firstPDF)
		case "/orders/order-b/packing-slip-pdf":
			writer.Header().Set("Content-Type", "application/pdf")
			_, _ = writer.Write(secondPDF)
		default:
			t.Fatalf("path = %q", request.URL.Path)
		}
	}))
	defer server.Close()
	client, err := faire.NewClient(faire.Config{BaseURL: server.URL, AccessToken: "test-token"})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}

	directory := t.TempDir()
	summary, err := downloadPackingSlips(context.Background(), client.Orders, []faire.Order{
		{ID: faire.Ptr(faire.OrderID("order-a")), DisplayID: faire.Ptr("DISPLAY-A")},
		{ID: faire.Ptr(faire.OrderID("order-b")), DisplayID: faire.Ptr("DISPLAY-B")},
	}, directory)
	if err != nil {
		t.Fatalf("downloadPackingSlips() error = %v", err)
	}
	if summary != (packingSlipSummary{downloaded: 2, combined: true}) {
		t.Fatalf("packing-slip summary = %#v, want two successes and a combined PDF", summary)
	}
	for filename, want := range map[string][]byte{"DISPLAY-A.pdf": firstPDF, "DISPLAY-B.pdf": secondPDF} {
		contents, err := os.ReadFile(filepath.Join(directory, filename))
		if err != nil || !reflect.DeepEqual(contents, want) {
			t.Fatalf("saved PDF %s = %d bytes, err=%v, want original PDF", filename, len(contents), err)
		}
	}
	mergedPDF, err := os.ReadFile(filepath.Join(directory, combinedPackingSlipsFilename))
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", combinedPackingSlipsFilename, err)
	}
	mergedDocument, err := gpdf.Open(mergedPDF)
	if err != nil {
		t.Fatalf("Open(combined PDF) error = %v", err)
	}
	pageCount, err := mergedDocument.PageCount()
	if err != nil || pageCount != 2 {
		t.Fatalf("combined page count = %d, err=%v, want 2", pageCount, err)
	}
}

// TestDownloadPackingSlipsForOrderIDsUsesOnlyPDFRequests verifies the standalone action makes exactly one packing-slip API request per selected order.
func TestDownloadPackingSlipsForOrderIDsUsesOnlyPDFRequests(t *testing.T) {
	t.Parallel()

	pdf := packingSlipTestPDF(t)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests++
		if request.Method != http.MethodGet {
			t.Fatalf("method = %q, want %q", request.Method, http.MethodGet)
		}
		switch request.URL.Path {
		case "/orders/bo_order-a/packing-slip-pdf", "/orders/bo_order-b/packing-slip-pdf":
			writer.Header().Set("Content-Type", "application/pdf")
			_, _ = writer.Write(pdf)
		default:
			t.Fatalf("unexpected request path %q; standalone packing slips must not fetch order details", request.URL.Path)
		}
	}))
	defer server.Close()
	client, err := faire.NewClient(faire.Config{BaseURL: server.URL, AccessToken: "test-token"})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}

	directory := t.TempDir()
	summary, err := downloadPackingSlipsForOrderIDs(context.Background(), client.Orders, []faire.OrderID{"bo_order-a", "bo_order-b"}, directory)
	if err != nil {
		t.Fatalf("downloadPackingSlipsForOrderIDs() error = %v", err)
	}
	if requests != 2 || summary != (packingSlipSummary{downloaded: 2, combined: true}) {
		t.Fatalf("requests = %d and summary = %#v, want exactly two PDF requests and two saved packing slips", requests, summary)
	}
	for _, filename := range []string{"ORDER-A.pdf", "ORDER-B.pdf", combinedPackingSlipsFilename} {
		if _, err := os.Stat(filepath.Join(directory, filename)); err != nil {
			t.Fatalf("Stat(%s) error = %v", filename, err)
		}
	}
}

// TestDownloadPackingSlipsRetainsSuccessfulPDFs verifies one failed download preserves successful individual and combined packing-slip PDFs.
func TestDownloadPackingSlipsRetainsSuccessfulPDFs(t *testing.T) {
	t.Parallel()

	firstPDF := packingSlipTestPDF(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/orders/order-a/packing-slip-pdf":
			writer.Header().Set("Content-Type", "application/pdf")
			_, _ = writer.Write(firstPDF)
		case "/orders/order-b/packing-slip-pdf":
			writer.WriteHeader(http.StatusInternalServerError)
		default:
			t.Fatalf("path = %q", request.URL.Path)
		}
	}))
	defer server.Close()
	client, err := faire.NewClient(faire.Config{BaseURL: server.URL, AccessToken: "test-token"})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}

	directory := t.TempDir()
	summary, err := downloadPackingSlips(context.Background(), client.Orders, []faire.Order{
		{ID: faire.Ptr(faire.OrderID("order-a")), DisplayID: faire.Ptr("DISPLAY-A")},
		{ID: faire.Ptr(faire.OrderID("order-b")), DisplayID: faire.Ptr("DISPLAY-B")},
	}, directory)
	if err != nil {
		t.Fatalf("downloadPackingSlips() error = %v", err)
	}
	if summary != (packingSlipSummary{downloaded: 1, failures: 1, combined: true}) {
		t.Fatalf("packing-slip summary = %#v, want one success, one failure, and a combined PDF", summary)
	}
	contents, err := os.ReadFile(filepath.Join(directory, "DISPLAY-A.pdf"))
	if err != nil || !reflect.DeepEqual(contents, firstPDF) {
		t.Fatalf("saved PDF = %d bytes, err=%v, want original PDF", len(contents), err)
	}
	mergedPDF, err := os.ReadFile(filepath.Join(directory, combinedPackingSlipsFilename))
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", combinedPackingSlipsFilename, err)
	}
	mergedDocument, err := gpdf.Open(mergedPDF)
	if err != nil {
		t.Fatalf("Open(combined PDF) error = %v", err)
	}
	pageCount, err := mergedDocument.PageCount()
	if err != nil || pageCount != 1 {
		t.Fatalf("combined page count = %d, err=%v, want 1", pageCount, err)
	}
}

// TestPackingSlipFilenamePrefersDisplayIDsAndAvoidsCollisions verifies saved PDFs remain easy to match without unsafe or duplicate paths.
func TestPackingSlipFilenamePrefersDisplayIDsAndAvoidsCollisions(t *testing.T) {
	t.Parallel()

	usedNames := make(map[string]struct{})
	first := packingSlipFilename(faire.Order{ID: faire.Ptr(faire.OrderID("order-1")), DisplayID: faire.Ptr("DISPLAY/1")}, 0, usedNames)
	second := packingSlipFilename(faire.Order{ID: faire.Ptr(faire.OrderID("order-2")), DisplayID: faire.Ptr("DISPLAY/1")}, 1, usedNames)
	fallback := packingSlipFilename(faire.Order{ID: faire.Ptr(faire.OrderID("order-3"))}, 2, usedNames)

	if first != "DISPLAY_1.pdf" || second != "DISPLAY_1-order-2.pdf" || fallback != "order-3.pdf" {
		t.Fatalf("packing-slip filenames = (%q, %q, %q), want display-ID, collision-safe, and ID fallback names", first, second, fallback)
	}
}

// TestOrderExportCompletionStatusReportsPartialPackingSlipFailures verifies successful artifacts remain visible when some PDFs cannot be downloaded.
func TestOrderExportCompletionStatusReportsPartialPackingSlipFailures(t *testing.T) {
	t.Parallel()

	files := orderExportFiles{
		folder:       "faire-new-orders-20260321142530",
		csv:          "faire-new-orders-20260321142530.csv",
		packingSlips: &packingSlipSummary{downloaded: 2, failures: 1},
	}
	message := files.completionMessage()
	if !strings.Contains(message, "Saved 2 packing slips in faire-new-orders-20260321142530.") || !strings.Contains(message, "1 packing slip could not be downloaded.") {
		t.Fatalf("completion message = %q, want saved and failed packing-slip counts", message)
	}
}

// TestPackingSlipExportCompletionStatusOmitsCSV verifies the standalone packing-slip action reports only its PDF artifacts.
func TestPackingSlipExportCompletionStatusOmitsCSV(t *testing.T) {
	t.Parallel()

	message := packingSlipExportCompletionStatus("faire-selected-orders-20260321142530", packingSlipSummary{downloaded: 2, combined: true})
	want := "Saved 2 packing slips in faire-selected-orders-20260321142530. Also created all-packing-slips.pdf."
	if message != want || strings.Contains(message, "CSV") {
		t.Fatalf("packing-slip completion message = %q, want %q without CSV", message, want)
	}
}

// TestPackingSlipOnlyCompletionMessageUsesPDFSummary verifies the export completion dialog does not render an empty CSV filename for the standalone action.
func TestPackingSlipOnlyCompletionMessageUsesPDFSummary(t *testing.T) {
	t.Parallel()

	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.orders.view.packingSlipsOnly = true
	ui.orders.view.completedExport = orderExportFiles{
		folder:       "faire-selected-orders-20260321142530",
		packingSlips: &packingSlipSummary{downloaded: 1, combined: true},
	}

	want := "Saved 1 packing slip in faire-selected-orders-20260321142530. Also created all-packing-slips.pdf."
	if message := ui.orders.view.completedExport.completionMessage(); message != want {
		t.Fatalf("orderExportCompletionMessage() = %q, want %q", message, want)
	}
}

// TestDrainStartupResultsMakesTheApplicationInteractive verifies background startup data becomes UI-owned only on the frame goroutine.
func TestDrainStartupResultsMakesTheApplicationInteractive(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "Preparing local data…")
	ui.preparingStartup = true
	ui.startupResults <- startupResult{
		connections: []connections.Connection{{ID: "connection-a", Label: "Brand A"}},
		status:      "Select a saved Faire brand connection to load its profile.",
	}

	ui.drainStartupResults()

	if ui.preparingStartup {
		t.Fatal("preparingStartup = true, want false after startup completion")
	}
	if len(ui.connections) != 1 || ui.connections[0].ID != "connection-a" || ui.status != "Select a saved Faire brand connection to load its profile." {
		t.Fatalf("startup state = {connections:%#v status:%q}, want applied completion result", ui.connections, ui.status)
	}
}

// TestShutdownReleasesOrdersPresentationState verifies window teardown cancels and drains tracked workers before releasing visible Orders rows.
func TestShutdownReleasesOrdersPresentationState(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ui := newDesktopUI(ctx, cancel, nil, nil, nil, "")
	ui.orders.view.state.Rows = []orders.Row{{DisplayID: "EFGH123456"}}
	ui.orders.view.state.Cursor = "next-page"
	workerStopped := make(chan struct{})
	ui.startWorker(func() {
		<-ctx.Done()
		close(workerStopped)
	})

	ui.shutdown()
	ui.shutdown()

	if ui.orders.view.state.Rows != nil || ui.orders.view.state.Cursor != "" {
		t.Fatalf("orders state = %#v, want rows and cursor cleared", ui.orders.view.state)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("shutdown() did not cancel the application context")
	}
	select {
	case <-workerStopped:
	default:
		t.Fatal("shutdown() returned before a tracked worker stopped")
	}
}

// TestLoadOrderDetailPublishesOnlyTypedPresentation verifies a local snapshot becomes a detail model without an API call.
func TestLoadOrderDetailPublishesOnlyTypedPresentation(t *testing.T) {
	ctx := context.Background()
	store, err := ordersstore.Open(ctx, filepath.Join(t.TempDir(), "orders.sqlite3"))
	if err != nil {
		t.Fatalf("ordersstore.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	orderID := faire.OrderID("order-1")
	displayID, updatedAt, notes, addressName := "DISPLAY-1", "2026-02-03T04:05:06Z", "Private note", "Ada's Antiques"
	order := faire.Order{ID: &orderID, DisplayID: &displayID, UpdatedAt: &updatedAt, Notes: &notes, Address: &faire.Address{Name: &addressName}}
	record, err := orderssync.RecordFromOrder("connection-a", order, time.Date(2026, 2, 3, 5, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("RecordFromOrder() error = %v", err)
	}
	if err := store.UpsertOrders(ctx, []ordersstore.OrderRecord{record}); err != nil {
		t.Fatalf("UpsertOrders() error = %v", err)
	}
	var result orderDetailResult
	loadOrderDetail(ctx, store, 1, "connection-a", orderID, func(value orderDetailResult) { result = value })
	if result.Status != "" || result.Detail.OrderID != orderID || result.Detail.DisplayID != displayID || result.Detail.Notes != notes || result.Detail.ShippingAddress.Name != addressName {
		t.Fatalf("detail result = %#v", result)
	}
}

// TestLocalRowsFormatRawDeliveryAndFinancialValues verifies cached table rows format raw delivery,
// API payout and commission values, including a first-order flat fee, only at presentation time while retaining purchase order numbers verbatim.
func TestLocalRowsFormatRawDeliveryAndFinancialValues(t *testing.T) {
	totalPayout, commissionBPS, commissionFlatFee := int64(999), int64(1500), int64(1000)
	purchaseOrderNumber := "  PO-123  "
	rows := localRows([]ordersstore.LocalRow{{OrderID: "order-1", DisplayID: "DISPLAY-1", AddressName: "Ada's Antiques", TotalPayoutAmountMinor: &totalPayout, TotalPayoutCurrency: "USD", CommissionBPS: &commissionBPS, CommissionFlatFeeAmountMinor: &commissionFlatFee, CommissionFlatFeeCurrency: "USD", PurchaseOrderNumber: purchaseOrderNumber}})
	if len(rows) != 1 || rows[0].Customer != "Ada's Antiques" || rows[0].TotalPayout != "$9.99" || rows[0].Commission != "15.00% + $10.00 | First order" || rows[0].PurchaseOrderNumber != purchaseOrderNumber {
		t.Fatalf("localRows() = %#v, want formatted raw values and an unformatted purchase order number", rows)
	}
}

// TestDrainOrderDetailResultsRejectsStaleSelection verifies an old snapshot worker cannot replace a newer detail selection.
func TestDrainOrderDetailResultsRejectsStaleSelection(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.activeConnectionID = "connection-b"
	ui.orders.view.orderDetailID = faire.OrderID("order-b")
	ui.orders.detailRequestID = 2
	ui.orders.view.orderDetailStatus = "current"
	ui.orders.detailResults <- orderDetailResult{RequestID: 1, ConnectionID: "connection-a", OrderID: faire.OrderID("order-a"), Detail: orders.Detail{DisplayID: "stale"}}

	ui.drainOrderDetailResults()

	if ui.orders.view.orderDetail.DisplayID != "" || ui.orders.view.orderDetailStatus != "current" {
		t.Fatalf("stale detail result changed current state: %#v, status=%q", ui.orders.view.orderDetail, ui.orders.view.orderDetailStatus)
	}
}

// TestDrainOrderDetailResultsUpdatesNewOrderCount verifies an accepted detail refresh updates the New tab badge.
func TestDrainOrderDetailResultsUpdatesNewOrderCount(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.activeConnectionID = "connection-a"
	ui.orders.detailRequestID = 1
	ui.orders.view.orderDetailID = faire.OrderID("order-a")
	ui.orders.view.orderDetailLoading = true
	ui.orders.detailResults <- orderDetailResult{RequestID: 1, ConnectionID: "connection-a", OrderID: faire.OrderID("order-a"), Detail: orders.Detail{DisplayID: "ORDER-A"}, NewOrdersCount: 2, ApplyNewOrdersCount: true}

	ui.drainOrderDetailResults()

	if ui.orders.view.newCount != 2 || ui.orders.view.orderDetail.DisplayID != "ORDER-A" || ui.orders.view.orderDetailLoading {
		t.Fatalf("detail result application = {newOrdersCount:%d detail:%#v loading:%t}, want count 2, ORDER-A, and completed loading", ui.orders.view.newCount, ui.orders.view.orderDetail, ui.orders.view.orderDetailLoading)
	}
}

// TestOrdersLoadErrorMessageKeepsBadRequestFeedbackSafe verifies invalid sync feedback identifies only a safe phase.
func TestOrdersLoadErrorMessageKeepsBadRequestFeedbackSafe(t *testing.T) {
	message := ordersLoadErrorMessage(&orderssync.ListError{Phase: orderssync.ListPhaseHistory, Cursor: true, Err: &faire.APIError{StatusCode: 400, Body: "private response"}})
	if !strings.Contains(message, "older order-history synchronization follow-up page") || strings.Contains(message, "private response") {
		t.Fatalf("ordersLoadErrorMessage() = %q", message)
	}
}

// TestDrainOrderResultsRestoresPersistedHistoryBoundary verifies a selected connection restores its retained initial-history date in the local filter editor.
func TestDrainOrderResultsRestoresPersistedHistoryBoundary(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.orders.loadRequestID = 1
	boundary := "2025-03-21T00:00:00Z"
	ui.orders.loadResults <- orderLoadResult{RequestID: 1, Rows: []orders.Row{}, Status: "Showing locally stored orders.", ApplyRows: true, UpdatedAtMin: boundary, ApplyBoundary: true}

	ui.drainOrderResults()

	if !ui.orders.view.historyBoundaryKnown || ui.orders.view.state.Query.UpdatedAtMin != boundary || ui.orders.view.updatedAt.Text() != historyBoundaryInput(boundary) {
		t.Fatalf("restored history boundary = %q, editor=%q, known=%v", ui.orders.view.state.Query.UpdatedAtMin, ui.orders.view.updatedAt.Text(), ui.orders.view.historyBoundaryKnown)
	}
}

// TestDrainOrderResultsUpdatesNewOrderCount verifies only the latest eligible Orders result can replace the New tab badge.
func TestDrainOrderResultsUpdatesNewOrderCount(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.orders.loadRequestID = 2
	ui.orders.view.newCount = 3
	ui.orders.loadResults <- orderLoadResult{RequestID: 1, NewOrdersCount: 99, ApplyNewOrdersCount: true}
	ui.orders.loadResults <- orderLoadResult{RequestID: 2, NewOrdersCount: 4, ApplyNewOrdersCount: true}

	ui.drainOrderResults()

	if ui.orders.view.newCount != 4 {
		t.Fatalf("newOrdersCount = %d, want 4", ui.orders.view.newCount)
	}
}

// TestDrainOrderResultsClearsRowsForAnEmptySuccessfulFilter verifies empty local state filters replace, rather than retain, stale rows.
func TestDrainOrderResultsClearsRowsForAnEmptySuccessfulFilter(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.orders.loadRequestID = 1
	ui.orders.view.state.Rows = []orders.Row{{ID: faire.OrderID("order-all"), DisplayID: "ALL-ORDER"}}
	ui.orders.view.state.Loaded = true
	ui.orders.loadResults <- orderLoadResult{RequestID: 1, Rows: []orders.Row{}, Status: "No locally stored orders match this state.", ApplyRows: true}

	ui.drainOrderResults()

	if len(ui.orders.view.state.Rows) != 0 || !ui.orders.view.state.Loaded || ui.orders.view.state.Status != "No locally stored orders match this state." {
		t.Fatalf("orders state = %#v, want an applied empty state-filter result", ui.orders.view.state)
	}
}

// TestDrainOrderResultsPreservesRowsForAFailedRefresh verifies errors do not erase a useful locally stored table.
func TestDrainOrderResultsPreservesRowsForAFailedRefresh(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.orders.loadRequestID = 1
	ui.orders.view.state.Rows = []orders.Row{{ID: faire.OrderID("order-local"), DisplayID: "LOCAL-ORDER"}}
	ui.orders.loadResults <- orderLoadResult{RequestID: 1, Status: "Orders could not be loaded."}

	ui.drainOrderResults()

	if len(ui.orders.view.state.Rows) != 1 || ui.orders.view.state.Status != "Orders could not be loaded." {
		t.Fatalf("orders state = %#v, want retained local rows and error status", ui.orders.view.state)
	}
}

// TestCancelEditorReturnsToDirectTokenCreation verifies cancellation resets every persistent Gio editor, including transient token text.
func TestCancelEditorReturnsToDirectTokenCreation(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.editorMode = connectionEditorEnvironmentImport
	ui.editing = connections.Connection{ID: "connection-id"}
	ui.labelEditor.SetText("Imported Brand")
	ui.environmentEditor.SetText("API_TOKEN_21C")
	ui.accessTokenEditor.SetText("transient-token")

	ui.resetEditor()

	if ui.editorMode != connectionEditorCreate {
		t.Fatalf("editorMode = %d, want %d", ui.editorMode, connectionEditorCreate)
	}
	if ui.editing != (connections.Connection{}) {
		t.Fatalf("editing = %#v, want zero value", ui.editing)
	}
	if ui.labelEditor.Text() != "" || ui.environmentEditor.Text() != "" || ui.accessTokenEditor.Text() != "" {
		t.Fatalf("editor fields were not cleared: label=%q environment=%q token=%q", ui.labelEditor.Text(), ui.environmentEditor.Text(), ui.accessTokenEditor.Text())
	}
}

// TestSelectConnectionScrollsToStatus verifies profile loading resets a deeply scrolled Brands list so its status feedback is visible.
func TestSelectConnectionScrollsToStatus(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, new(app.Window), nil, nil, "")
	ui.brandsList.Position.First = 12
	ui.brandsList.Position.Offset = -24
	ui.brandsList.Position.BeforeEnd = true

	ui.selectConnection("connection-id")

	if ui.brandsList.Position != (layout.Position{}) {
		t.Fatalf("brands list position = %#v, want zero position", ui.brandsList.Position)
	}
	if ui.status != "Saved connections are unavailable. Restart the app after resolving the credential-store issue." {
		t.Fatalf("status = %q, want unavailable-connections guidance", ui.status)
	}
}

// TestRequestBrandIDRefreshWithoutManagerKeepsFailureSafe verifies the repair action does not start work without saved-connection support and makes its feedback visible.
func TestRequestBrandIDRefreshWithoutManagerKeepsFailureSafe(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.connectionsList.Position.First = 12
	ui.connectionsList.Position.Offset = -24
	ui.connectionsList.Position.BeforeEnd = true

	ui.requestBrandIDRefresh(connections.Connection{ID: "connection-id", Label: "Brand"})

	want := "Saved connections are unavailable. Restart the app after resolving the credential-store issue."
	if ui.connectionsList.Position != (layout.Position{}) {
		t.Fatalf("connections list position = %#v, want zero position", ui.connectionsList.Position)
	}
	if ui.managementStatus != want || ui.status != want {
		t.Fatalf("Brand ID refresh status = management=%q status=%q, want %q", ui.managementStatus, ui.status, want)
	}
}

// TestBeginMetadataEditScrollsToForm verifies an edit request resets a deeply scrolled connection list so the editor is visible.
func TestBeginMetadataEditScrollsToForm(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, new(app.Window), nil, nil, "")
	ui.connectionsList.Position.First = 12
	ui.connectionsList.Position.Offset = -24
	ui.connectionsList.Position.BeforeEnd = true
	connection := connections.Connection{ID: "connection-id", Label: "Brand", BrandID: faire.BrandID("brand-id")}

	ui.beginMetadataEdit(connection)

	if ui.connectionsList.Position != (layout.Position{}) {
		t.Fatalf("connections list position = %#v, want zero position", ui.connectionsList.Position)
	}
	if ui.editorMode != connectionEditorMetadata || ui.labelEditor.Text() != "Brand" {
		t.Fatalf("metadata editor was not prepared: mode=%d label=%q", ui.editorMode, ui.labelEditor.Text())
	}
}

// TestReconcileRowControlsRemovesDeletedConnections verifies stable Gio click state is retained only for active connection rows.
func TestReconcileRowControlsRemovesDeletedConnections(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, []connections.Connection{{ID: "kept"}}, "")
	kept := ui.rowControlsFor("kept")
	ui.rowControlsFor("deleted")

	ui.reconcileRowControls()

	if got := ui.rowControls["kept"]; got != kept {
		t.Fatalf("kept row controls = %p, want original %p", got, kept)
	}
	if _, ok := ui.rowControls["deleted"]; ok {
		t.Fatal("deleted row controls still exist")
	}
}

// TestRequestDeleteRequiresConfirmationState verifies row deletion only opens metadata-only modal state.
func TestRequestDeleteRequiresConfirmationState(t *testing.T) {
	connection := connections.Connection{ID: "connection-id", Label: "Brand"}
	ui := newDesktopUI(context.Background(), func() {}, new(app.Window), nil, nil, "")

	ui.requestDelete(connection)

	if !ui.deleteDialog.open || ui.deleteDialog.connection != connection {
		t.Fatalf("delete dialog = %#v, want open dialog for %#v", ui.deleteDialog, connection)
	}
}

// TestExplicitEnvironmentTokenReadsOnlyTheNamedVariable verifies explicit imports trim only the variable name.
func TestExplicitEnvironmentTokenReadsOnlyTheNamedVariable(t *testing.T) {
	const environmentName = "FAIRE_GUI_IMPORT_TEST_TOKEN"
	const accessToken = "test-direct-token"
	t.Setenv(environmentName, accessToken)

	got, err := explicitEnvironmentToken(" " + environmentName + " ")
	if err != nil {
		t.Fatalf("explicitEnvironmentToken() error = %v", err)
	}
	if got != accessToken {
		t.Fatalf("explicitEnvironmentToken() = %q, want %q", got, accessToken)
	}
}

// TestExplicitEnvironmentTokenRejectsEmptyVariables verifies imports require a non-empty explicit source.
func TestExplicitEnvironmentTokenRejectsEmptyVariables(t *testing.T) {
	t.Setenv("FAIRE_GUI_IMPORT_EMPTY_TEST_TOKEN", "")

	if _, err := explicitEnvironmentToken("FAIRE_GUI_IMPORT_EMPTY_TEST_TOKEN"); err == nil {
		t.Fatal("explicitEnvironmentToken() error = nil, want missing-or-empty variable error")
	}
}

// TestProcessingRequestForOrderPreservesRequestedShipDates verifies requested ship dates suppress the optional expected date payload.
func TestProcessingRequestForOrderPreservesRequestedShipDates(t *testing.T) {
	expected := "2026-09-10"
	requested := "2026-09-12T00:00:00Z"

	if request := processingRequestForOrder(&faire.Order{RequestedShipDate: &requested}, expected); request.ExpectedShipDate != nil {
		t.Fatalf("request for requested date = %#v, want omitted expected ship date", request)
	}
	if request := processingRequestForOrder(&faire.Order{}, expected); request.ExpectedShipDate == nil || *request.ExpectedShipDate != expected {
		t.Fatalf("request without requested date = %#v, want expected date %q", request, expected)
	}
	if request := processingRequestForOrder(nil, expected); request.ExpectedShipDate != nil {
		t.Fatalf("request without a fetched order = %#v, want omitted expected ship date", request)
	}
}

// TestStoredOrderFromSnapshotValidatesLocalIdentity verifies the bulk processing lookup trusts only a current, matching SQLite snapshot.
func TestStoredOrderFromSnapshotValidatesLocalIdentity(t *testing.T) {
	orderID := faire.OrderID("order-1")
	requestedShipDate := "2026-09-12T00:00:00Z"
	snapshot := ordersstore.Snapshot{
		SnapshotSchemaVersion: ordersstore.SnapshotSchemaVersion,
		SnapshotJSON:          `{"id":"order-1","requested_ship_date":"2026-09-12T00:00:00Z"}`,
	}

	order, valid := storedOrderFromSnapshot(snapshot, orderID)
	if !valid || order.RequestedShipDate == nil || *order.RequestedShipDate != requestedShipDate {
		t.Fatalf("storedOrderFromSnapshot() = (%#v, %t), want matching requested ship date", order, valid)
	}
	if _, valid := storedOrderFromSnapshot(snapshot, faire.OrderID("other-order")); valid {
		t.Fatal("mismatched local order ID is valid")
	}
	snapshot.SnapshotSchemaVersion++
	if _, valid := storedOrderFromSnapshot(snapshot, orderID); valid {
		t.Fatal("unsupported local snapshot schema is valid")
	}
}

// TestCalendarGridStartUsesSundayAndPreservesDateOnlyValues verifies the calendar supports a deterministic six-week Sunday-first layout.
func TestCalendarGridStartUsesSundayAndPreservesDateOnlyValues(t *testing.T) {
	month := time.Date(2026, time.September, 14, 16, 30, 0, 0, time.Local)
	start := calendarGridStart(month)
	if start.Weekday() != time.Sunday || start.Format("2006-01-02") != "2026-08-30" {
		t.Fatalf("calendarGridStart() = %s (%s), want Sunday 2026-08-30", start.Format(time.RFC3339), start.Weekday())
	}
	day := calendarDay(month)
	if day.Hour() != 0 || day.Minute() != 0 || day.Location() != time.Local {
		t.Fatalf("calendarDay() = %s, want local midnight", day.Format(time.RFC3339))
	}
}

// TestExpectedShipTimestampPreservesCalendarDate verifies selected calendar dates retain their local offset in Faire-compatible timestamps.
func TestExpectedShipTimestampPreservesCalendarDate(t *testing.T) {
	selected := time.Date(2026, time.September, 10, 18, 45, 0, 0, time.FixedZone("UTC-7", -7*60*60))

	if got := expectedShipTimestamp(selected); got != "2026-09-10T00:00:00-07:00" {
		t.Fatalf("expectedShipTimestamp() = %q, want local midnight on the selected calendar date", got)
	}
}

// TestValidShipDateRejectsPastDates verifies that confirmation is available only for local calendar dates today or later.
func TestValidShipDateRejectsPastDates(t *testing.T) {
	current := time.Date(2026, time.September, 6, 14, 30, 0, 0, time.Local)
	if validShipDate(time.Date(2026, time.September, 5, 23, 59, 0, 0, time.Local), current) {
		t.Fatal("past ship date is valid")
	}
	if !validShipDate(time.Date(2026, time.September, 6, 0, 0, 0, 0, time.Local), current) {
		t.Fatal("today's ship date is invalid")
	}
	if !validShipDate(time.Date(2026, time.September, 7, 0, 0, 0, 0, time.Local), current) {
		t.Fatal("future ship date is invalid")
	}
	if validShipDate(time.Time{}, current) {
		t.Fatal("empty ship date is valid")
	}
}

// TestDrainProcessingResultsUpdatesVisibleRowsAndSelection verifies successful processing updates the table and leaves failed orders selected.
func TestDrainProcessingResultsUpdatesVisibleRowsAndSelection(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	ui.activeConnectionID = "connection-a"
	ui.orders.processingRequestID = 1
	ui.orders.view.processingOrders = true
	ui.orders.view.state.SelectedIDs = map[faire.OrderID]struct{}{"order-1": {}, "order-2": {}}
	ui.orders.view.state.Rows = []orders.Row{{ID: "order-1", Status: "New"}, {ID: "order-2", Status: "New"}}
	ui.orders.processingResults <- orderProcessingResult{
		RequestID:    1,
		ConnectionID: "connection-a",
		ProcessedIDs: []faire.OrderID{"order-1"},
		Rows:         map[faire.OrderID]orders.Row{"order-1": {ID: "order-1", Status: "Processing"}},
		Status:       "Moved 1 selected order to processing.",
	}

	ui.drainOrderProcessingResults()

	if ui.orders.view.processingOrders || ui.orders.view.state.Rows[0].Status != "Processing" || ui.orders.view.state.Status != "Moved 1 selected order to processing." {
		t.Fatalf("processing result application = %#v", ui.orders.view)
	}
	if _, selected := ui.orders.view.state.SelectedIDs["order-1"]; selected {
		t.Fatal("processed order remains selected")
	}
	if _, selected := ui.orders.view.state.SelectedIDs["order-2"]; !selected {
		t.Fatal("failed order was removed from selection")
	}
}
