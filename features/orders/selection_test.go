package orders

import (
	"maps"
	"testing"

	"github.com/Fepozopo/faire-gui/faire"
)

// TestSelectRowTogglesAnOrder verifies an ordinary click toggles a valid order ID.
func TestSelectRowTogglesAnOrder(t *testing.T) {
	state := State{}
	orderID := faire.OrderID("bo_first")
	state.SelectRow(orderID, false)
	if !state.IsSelected(orderID) {
		t.Fatal("selected order is missing")
	}
	state.SelectRow(orderID, false)
	if state.IsSelected(orderID) {
		t.Fatal("selected order remains after a second toggle")
	}
}

// TestSelectRowExtendsAgainstCurrentRows verifies range selection after the
// table is reordered or its previous anchor is no longer loaded.
func TestSelectRowExtendsAgainstCurrentRows(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows []Row
		want map[faire.OrderID]struct{}
	}{
		{
			name: "backward after reorder, ignoring unidentified rows",
			rows: []Row{{ID: "end"}, {ID: "middle"}, {}, {ID: "start"}, {ID: "outside"}},
			want: map[faire.OrderID]struct{}{"start": {}, "middle": {}, "end": {}},
		},
		{
			name: "anchor not loaded",
			rows: []Row{{ID: "outside"}, {ID: "middle"}, {ID: "end"}},
			want: map[faire.OrderID]struct{}{"start": {}, "end": {}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := State{Rows: []Row{{ID: "start"}, {ID: "middle"}, {ID: "end"}}}
			state.SelectRow("start", false)
			state.Rows = tc.rows
			state.SelectRow("end", true)
			if !maps.Equal(state.SelectedIDs, tc.want) {
				t.Fatalf("selection after range click = %v, want %v", state.SelectedIDs, tc.want)
			}
		})
	}
}

// TestSelectVisiblePreservesSelectionOutsideTheCurrentRows verifies pagination does not discard selections from another page.
func TestSelectVisiblePreservesSelectionOutsideTheCurrentRows(t *testing.T) {
	state := State{SelectedIDs: map[faire.OrderID]struct{}{"bo_previous": {}}}
	state.SelectVisible([]Row{{ID: "bo_first"}, {ID: "bo_second"}, {}})
	want := map[faire.OrderID]struct{}{"bo_previous": {}, "bo_first": {}, "bo_second": {}}
	if len(state.SelectedIDs) != len(want) {
		t.Fatalf("SelectedIDs = %#v, want %#v", state.SelectedIDs, want)
	}
	for orderID := range want {
		if !state.IsSelected(orderID) {
			t.Errorf("SelectedIDs is missing %q", orderID)
		}
	}
}

// TestClearSelectionResetsRange verifies clearing removes selected orders and
// makes a subsequent Shift-click behave like an ordinary click.
func TestClearSelectionResetsRange(t *testing.T) {
	state := State{Rows: []Row{{ID: "first"}, {ID: "second"}}}
	state.SelectRow("first", false)
	state.SelectRow("second", true)
	state.ClearSelection()
	if len(state.SelectedIDs) != 0 {
		t.Fatalf("selection after clearing = %v, want empty", state.SelectedIDs)
	}
	state.SelectRow("second", true)
	want := map[faire.OrderID]struct{}{"second": {}}
	if !maps.Equal(state.SelectedIDs, want) {
		t.Fatalf("selection after Shift-click without an anchor = %v, want %v", state.SelectedIDs, want)
	}
}

// TestSelectRowIgnoresEmptyID verifies invalid row data cannot enable a bulk action.
func TestSelectRowIgnoresEmptyID(t *testing.T) {
	state := State{}
	state.SelectRow("", false)
	if len(state.SelectedIDs) != 0 {
		t.Fatalf("SelectedIDs = %#v, want empty", state.SelectedIDs)
	}
}
