package application

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Fepozopo/faire-gui/faire"
)

// TestOrderExportRawJSONPreservesEveryListResponse verifies that opt-in exports save all original
// response pages, including metadata and fields absent from the CSV, without refetching them.
func TestOrderExportRawJSONPreservesEveryListResponse(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	const firstPage = `{"orders": [{"id":"order-1","state":"NEW","future_field":9007199254740993}], "cursor":"page-2"}`
	const secondPage = `{"orders": [{"id":"order-2","state":"NEW"},{"id":"order-3","state":"BACKORDERED"}], "page_metadata":null}`
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/brands/profile":
			_, _ = w.Write([]byte(`{"brand_id":"b_56pfaass"}`))
		case "/orders":
			requests.Add(1)
			switch r.URL.Query().Get("cursor") {
			case "":
				_, _ = w.Write([]byte(firstPage))
			case "page-2":
				_, _ = w.Write([]byte(secondPage))
			default:
				t.Errorf("unexpected cursor %q", r.URL.Query().Get("cursor"))
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			t.Errorf("unexpected request %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	client, err := faire.NewClient(faire.Config{BaseURL: server.URL, AccessToken: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	ui := newDesktopUI(t.Context(), func() {}, nil, nil, nil, "")
	ui.orders.exportOrders(0, client, orderExportNew, nil, orderExportOptions{IncludeRawJSON: true}, nil)
	ui.orders.drainExportResults()
	message := ui.orders.view.completedExport.completionMessage()
	if !ui.orders.view.csvExportCompletedOpen || !strings.Contains(message, ".json") {
		t.Errorf("completion did not report the JSON file: %q", message)
	}

	downloads := filepath.Join(home, "Downloads")
	paths, err := filepath.Glob(filepath.Join(downloads, "*", "*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("JSON files = %v, err = %v; want one JSON sidecar in the export folder", paths, err)
	}
	contents, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	var responses []json.RawMessage
	if err := json.Unmarshal(contents, &responses); err != nil {
		t.Fatal(err)
	}
	if want := []json.RawMessage{json.RawMessage(firstPage), json.RawMessage(secondPage)}; !reflect.DeepEqual(responses, want) {
		t.Fatalf("saved responses = %s, want original API pages %s", responses, want)
	}
	if got := requests.Load(); got != 2 {
		t.Errorf("order list requests = %d, want 2", got)
	}
	// Windows inherits file ACLs from the destination folder rather than using Unix permission bits.
	if runtime.GOOS != "windows" {
		info, err := os.Stat(paths[0])
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("JSON file permissions = %o, want 600", got)
		}
	}

	csvContents, err := os.ReadFile(strings.TrimSuffix(paths[0], ".json") + ".csv")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(string(csvContents))).ReadAll()
	if err != nil || len(rows) != 2 || rows[0][0] != "order-1" || rows[1][0] != "order-2" {
		t.Fatalf("CSV rows = %v, err = %v; want only the two New orders", rows, err)
	}
}
