package application

import (
	"context"
	"image"
	"maps"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Fepozopo/faire-gui/faire"
	"github.com/Fepozopo/faire-gui/features/orders"
)

// TestOrdersShiftClickSelectsLoadedRange verifies that real Gio pointer events
// select a range in table order, including rows outside the current viewport.
func TestOrdersShiftClickSelectsLoadedRange(t *testing.T) {
	ui := newDesktopUI(context.Background(), func() {}, nil, nil, nil, "")
	state := &ui.orders.view.state
	state.Rows = []orders.Row{
		{ID: "separate"}, {ID: "start"}, {ID: "z-middle"}, {ID: "a-middle"}, {ID: "end"}, {ID: "untouched"},
	}

	var router input.Router
	var ops op.Ops
	// Publish only the current row's hit targets to simulate scrolling while
	// keeping all loaded rows in the table model.
	frame := func(index int) {
		ops.Reset()
		ui.layoutOrdersListItem(layout.Context{
			Ops: &ops, Source: router.Source(),
			Constraints: layout.Constraints{Max: image.Pt(1800, 100)},
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		}, index)
		router.Frame(&ops)
	}
	// Deliver a primary mouse click within the row's checkbox column.
	click := func(index int, modifiers key.Modifiers) {
		frame(index)
		position := f32.Pt(20, 20)
		router.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: position, Modifiers: modifiers},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: position, Modifiers: modifiers},
		)
		frame(index)
	}

	click(0, 0)
	click(1, 0)
	wantPlain := map[faire.OrderID]struct{}{"separate": {}, "start": {}}
	if !maps.Equal(state.SelectedIDs, wantPlain) {
		t.Fatalf("selection after plain clicks = %v, want %v", state.SelectedIDs, wantPlain)
	}
	click(4, key.ModShift)
	wantRange := map[faire.OrderID]struct{}{"separate": {}, "start": {}, "z-middle": {}, "a-middle": {}, "end": {}}
	if !maps.Equal(state.SelectedIDs, wantRange) {
		t.Fatalf("selection after Shift-click = %v, want %v", state.SelectedIDs, wantRange)
	}
}
