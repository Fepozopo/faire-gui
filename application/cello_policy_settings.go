package application

import (
	"errors"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Fepozopo/faire-gui/features/orders"
)

// celloPolicyPageState owns the draft path and controls for the per-user BSC policy setting.
// The loaded snapshot lives in the Orders controller and changes only after a successful save or startup load.
type celloPolicyPageState struct {
	path         widget.Editor
	browse, save widget.Clickable
	busy         bool
	status       string
	results      chan celloPolicyResult
}

// celloPolicyResult reports the path and any error from choosing, loading, or saving a policy file.
// policies is set only when the file was successfully loaded for use by Orders.
type celloPolicyResult struct {
	path     string
	policies *orders.CelloPolicies
	err      error
}

// layoutCelloPolicySettings renders the BSC policy path editor, native picker, and save action for the current frame.
func (ui *DesktopUI) layoutCelloPolicySettings(gtx layout.Context) layout.Dimensions {
	page := &ui.celloPolicy
	if !page.busy {
		switch {
		case page.browse.Clicked(gtx):
			ui.startCelloPolicyWork("Choose a JSON file…", func() celloPolicyResult {
				path, err := chooseFile(ui.ctx, "json")
				if err != nil {
					return celloPolicyResult{err: errors.New("file selection was canceled or unavailable; you can enter the path manually")}
				}
				return celloPolicyResult{path: path}
			})
		case page.save.Clicked(gtx):
			ui.startCelloPolicySave(page.path.Text())
		}
	}
	page.path.ReadOnly = page.busy
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(material.H3(ui.theme, "Cello policy file").Layout),
		fieldSpacer(),
		layout.Rigid(bodyText(ui.theme, "BSC order CSV exports require a policy JSON file. Choose a local file, mounted shared drive, or synced Dropbox or Google Drive file. Web links are not supported.", mutedTextColor)),
		fieldSpacer(),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return outlinedInputField(gtx, ui.theme, &page.path, "Absolute path to cello policy JSON")
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if page.busy {
						return disabledPrimaryButton(ui.theme, "Browse…")(gtx)
					}
					return primaryButton(ui.theme, &page.browse, "Browse…")(gtx)
				}),
			)
		}),
		fieldSpacer(),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if page.busy {
				return disabledPrimaryButton(ui.theme, "Save and reload")(gtx)
			}
			return primaryButton(ui.theme, &page.save, "Save and reload")(gtx)
		}),
		fieldSpacer(),
		layout.Rigid(statusText(ui.theme, page.status)),
	)
}

// startCelloPolicySave validates the draft path and persists it off the frame goroutine.
func (ui *DesktopUI) startCelloPolicySave(path string) {
	ui.startCelloPolicyWork("Validating policy file…", func() celloPolicyResult {
		settingsFile, err := settingsPath()
		if err != nil {
			return celloPolicyResult{err: err}
		}
		policies, err := saveCelloPolicyFile(settingsFile, path)
		return celloPolicyResult{path: path, policies: policies, err: err}
	})
}

// startCelloPolicyWork displays status while work runs in a worker and publishes its result for the frame loop.
func (ui *DesktopUI) startCelloPolicyWork(status string, work func() celloPolicyResult) {
	page := &ui.celloPolicy
	page.busy = true
	page.status = status
	results := page.results
	ui.startWorker(func() {
		result := work()
		select {
		case results <- result:
			ui.invalidate()
		case <-ui.ctx.Done():
		}
	})
}

// drainCelloPolicyResults applies a completed file selection or saved policy on the frame goroutine.
func (ui *DesktopUI) drainCelloPolicyResults() {
	page := &ui.celloPolicy
	select {
	case result := <-page.results:
		page.busy = false
		switch {
		case result.err != nil:
			page.status = "Policy setting unchanged: " + result.err.Error()
		case result.policies != nil:
			ui.orders.celloPolicies = result.policies
			page.status = "Cello policy file saved and loaded."
		default:
			page.path.SetText(result.path)
			page.status = "Select Save and reload to use this file."
		}
	default:
	}
}
