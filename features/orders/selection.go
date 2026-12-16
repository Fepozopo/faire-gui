package orders

import (
	"slices"

	"github.com/Fepozopo/faire-gui/faire"
)

// SelectRow toggles the clicked order and anchors subsequent range selections to it.
// If extend is true and both endpoints are loaded, it adds the inclusive range in
// table order without moving the anchor or clearing other selections. Empty IDs are ignored.
func (s *State) SelectRow(id faire.OrderID, extend bool) {
	if id == "" {
		return
	}
	if extend && s.selectionAnchor != "" {
		// Resolve by ID against current rows because sorting and loading can move the anchor.
		anchor := slices.IndexFunc(s.Rows, func(row Row) bool { return row.ID == s.selectionAnchor })
		end := slices.IndexFunc(s.Rows, func(row Row) bool { return row.ID == id })
		if anchor >= 0 && end >= 0 {
			s.SelectVisible(s.Rows[min(anchor, end) : max(anchor, end)+1])
			return
		}
	}
	s.selectionAnchor = id
	if s.SelectedIDs == nil {
		s.SelectedIDs = make(map[faire.OrderID]struct{})
	}
	if _, selected := s.SelectedIDs[id]; selected {
		delete(s.SelectedIDs, id)
		return
	}
	s.SelectedIDs[id] = struct{}{}
}

// SelectVisible adds every identified row to the selected-ID map. It only adds
// values, rather than replacing the map, so selecting another visible page does
// not unexpectedly discard a user's earlier bulk-action selection.
func (s *State) SelectVisible(rows []Row) {
	if s.SelectedIDs == nil {
		s.SelectedIDs = make(map[faire.OrderID]struct{})
	}
	for _, row := range rows {
		if row.ID != "" {
			s.SelectedIDs[row.ID] = struct{}{}
		}
	}
}

// ClearSelection removes every selected order and forgets the range anchor.
// It preserves the selection map for reuse on the next interaction.
func (s *State) ClearSelection() {
	clear(s.SelectedIDs)
	s.selectionAnchor = ""
}

// IsSelected reports whether id is currently selected for an orders bulk action.
func (s State) IsSelected(id faire.OrderID) bool {
	_, selected := s.SelectedIDs[id]
	return selected
}
