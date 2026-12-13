package application

import (
	"fmt"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/Fepozopo/faire-gui/features/orders"
)

// orderCelloReviewRequest carries worker-prepared entries and a write continuation scoped to the exact reviewed export snapshot.
// options describes the requested files for the review copy. Discarding the request cancels the export before writing any files.
type orderCelloReviewRequest struct {
	entries []orders.CelloReviewEntry
	options orderExportOptions
	write   func([]orders.CelloEdit)
}

// celloReviewDialog retains the scroll state, and the quantity and price controls for each reviewed line, on Gio's frame goroutine.
type celloReviewDialog struct {
	request *orderCelloReviewRequest
	inputs  [][]celloLineInput
	list    widget.List
	confirm widget.Clickable
	cancel  widget.Clickable
	problem string
}

// celloLineInput retains one line's editors and its explicit choice to keep the ordered values.
type celloLineInput struct {
	keep     widget.Bool
	quantity widget.Editor
	price    widget.Editor
}

// newCelloReviewDialog initializes price defaults for required orders; optional, notes-only, and multi-line orders are unchanged by default.
func newCelloReviewDialog(request *orderCelloReviewRequest) *celloReviewDialog {
	dialog := &celloReviewDialog{request: request, inputs: make([][]celloLineInput, len(request.entries))}
	dialog.list.Axis = layout.Vertical
	for i, entry := range request.entries {
		dialog.inputs[i] = make([]celloLineInput, len(entry.Lines))
		for j, line := range entry.Lines {
			input := &dialog.inputs[i][j]
			input.quantity.SingleLine, input.price.SingleLine = true, true
			input.keep.Value = !entry.Policy.RequiresCello() || len(entry.Lines) > 1
			price := line.ProposedPrice
			if input.keep.Value {
				// Show existing values when the operator opts to edit, without treating them as approved edits.
				price = line.ExistingPrice
				if line.ExistingQuantity != nil && *line.ExistingQuantity >= 0 {
					input.quantity.SetText(strconv.FormatInt(*line.ExistingQuantity, 10))
				}
			}
			if price != nil && *price >= 0 {
				input.price.SetText(orders.FormatCents(*price))
			}
		}
	}
	return dialog
}

// cancelCelloReview discards the unwritten review snapshot and returns the UI to its normal export state.
func (controller *ordersController) cancelCelloReview() {
	controller.view.celloReview = nil
	controller.view.exporting = false
	controller.view.state.Status = "Order export was canceled."
}

// confirmCelloReview validates opted-in line edits and starts the export worker only if every edited line is valid.
// On failure it keeps the draft and brings the first order needing correction into view.
func (controller *ordersController) confirmCelloReview() {
	dialog := controller.view.celloReview
	var edits []orders.CelloEdit
	for i, entry := range dialog.request.entries {
		for j, line := range entry.Lines {
			input := &dialog.inputs[i][j]
			if input.keep.Value {
				continue
			}
			edit, err := line.ParseEdit(input.quantity.Text(), input.price.Text())
			if err != nil {
				dialog.problem = fmt.Sprintf("Order %s, %s: %s", entry.OrderLabel, celloLineLabel(line), err)
				dialog.list.Position = layout.Position{First: i, BeforeEnd: true}
				return
			}
			edits = append(edits, edit)
		}
	}
	controller.view.celloReview = nil
	controller.view.state.Status = "Exporting orders…"
	write := dialog.request.write
	controller.startWorker(func() { write(edits) })
}

// celloReviewWidth gives the order summary and line controls more room than a standard modal.
const celloReviewWidth unit.Dp = 660

// layoutCelloReview renders a wide, scrollable order review with fixed export and cancel actions.
func (ui *DesktopUI) layoutCelloReview(gtx layout.Context) layout.Dimensions {
	dialog := ui.orders.view.celloReview
	// Gio's button layout drains click events. Capture them now, then render to process pending editor input before confirming.
	cancel, confirm := dialog.cancel.Clicked(gtx), dialog.confirm.Clicked(gtx)
	description := "Ordered units aren’t a card count. Enter how many need cello (0 leaves no line). Changes apply only to the CSV."
	switch options := dialog.request.options; {
	case options.IncludeRawJSON && options.IncludePackingSlips:
		description += " Raw JSON and packing slips stay as received from Faire."
	case options.IncludeRawJSON:
		description += " Raw JSON stays as received from Faire."
	case options.IncludePackingSlips:
		description += " Packing slips come from Faire and will not show these changes."
	}
	dimensions := modalPanel(gtx, ui, "Review cello", celloReviewWidth, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(bodyText(ui.theme, description, mutedTextColor)),
			fieldSpacer(),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				// Gio's material list clips the order forms to the viewport and provides a scrollbar for long batches.
				return material.List(ui.theme, &dialog.list).Layout(gtx, len(dialog.request.entries), func(gtx layout.Context, i int) layout.Dimensions {
					return ui.layoutCelloEntry(gtx, dialog.request.entries[i], dialog.inputs[i])
				})
			}),
			fieldSpacer(),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if dialog.problem == "" {
					return layout.Dimensions{}
				}
				return bodyText(ui.theme, dialog.problem, dangerColor)(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Rigid(primaryButton(ui.theme, &dialog.confirm, "Confirm export")),
					layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
					layout.Rigid(primaryButton(ui.theme, &dialog.cancel, "Cancel")),
				)
			}),
		)
	})
	if cancel {
		ui.orders.cancelCelloReview()
		ui.invalidate()
	} else if confirm {
		ui.orders.confirmCelloReview()
		ui.invalidate()
	}
	return dimensions
}

// layoutCelloEntry renders the account policy, order summary, optional cello reminder, and line controls.
func (ui *DesktopUI) layoutCelloEntry(gtx layout.Context, entry orders.CelloReviewEntry, inputs []celloLineInput) layout.Dimensions {
	return layout.Inset{Right: unit.Dp(8), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return outlinedPanel(gtx, cardBackground, panelBorderColor, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				children := []layout.FlexChild{
					layout.Rigid(material.H6(ui.theme, strings.TrimSpace(entry.Company)+" · "+entry.OrderLabel).Layout),
					layout.Rigid(bodyText(ui.theme, string(entry.Policy)+" · "+celloOrderQuantityLabel(entry), mutedTextColor)),
				}
				if entry.Policy == orders.CelloUsuallyOrders {
					children = append(children, layout.Rigid(bodyText(ui.theme, celloOrderStatus(entry), primaryButtonColor)))
				}
				if entry.Note != "" {
					children = append(children, layout.Rigid(bodyText(ui.theme, "Note: "+entry.Note, mutedTextColor)))
				}
				if entry.ManualIssue != "" {
					children = append(children, layout.Rigid(bodyText(ui.theme, "Manual attention: "+entry.ManualIssue, dangerColor)))
				}
				for i, line := range entry.Lines {
					children = append(children, fieldSpacer(), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return ui.layoutCelloLine(gtx, line, &inputs[i])
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			})
		})
	})
}

// celloOrderStatus reports whether a reviewed order included a CELLO line; an empty item payload is inconclusive.
func celloOrderStatus(entry orders.CelloReviewEntry) string {
	if entry.Lines[0].Number > 0 {
		return "CELLO on this order."
	}
	if entry.NonCelloLines == 0 {
		return "Cannot check for CELLO: no order items returned."
	}
	return "No CELLO ordered. Consider checking with the customer."
}

// celloOrderQuantityLabel summarizes the non-CELLO order lines without implying that their units are cards.
func celloOrderQuantityLabel(entry orders.CelloReviewEntry) string {
	if entry.OrderedUnits == nil && entry.NonCelloLines == 0 {
		return "No order items returned"
	}
	units := "unavailable"
	if entry.OrderedUnits != nil {
		units = strconv.FormatInt(*entry.OrderedUnits, 10)
	}
	return fmt.Sprintf("Units: %s · Lines: %d", units, entry.NonCelloLines)
}

// layoutCelloLine displays source values and a suggested price and allows the operator to keep or edit the exact line.
func (ui *DesktopUI) layoutCelloLine(gtx layout.Context, line orders.CelloLine, input *celloLineInput) layout.Dimensions {
	existing := "No existing CELLO line"
	if line.Number > 0 {
		existing = fmt.Sprintf("%s ordered: %s", celloLineLabel(line), celloLineValues(line.ExistingQuantity, line.ExistingPrice))
	}
	children := []layout.FlexChild{
		layout.Rigid(bodyText(ui.theme, existing, mutedTextColor)),
	}
	if line.ProposedPrice != nil {
		label := "Suggested price: $" + orders.FormatCents(*line.ProposedPrice) + "/piece"
		children = append(children, layout.Rigid(bodyText(ui.theme, label, primaryButtonColor)))
	}
	keep := "Keep line as ordered"
	if line.Number == 0 {
		keep = "Keep order without cello"
	}
	// Update before choosing whether to render the editors so a checkbox click takes effect in this frame.
	input.keep.Update(gtx)
	children = append(children, layout.Rigid(material.CheckBox(ui.theme, &input.keep, keep).Layout))
	if !input.keep.Value {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Flexed(1, ui.celloEditor("Final quantity", "Enter pieces", &input.quantity)),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Flexed(1, ui.celloEditor("Price per piece ($)", "e.g. 0.25", &input.price)),
			)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// celloEditor pairs a persistent field label with the dialog's quantity or price editor.
func (ui *DesktopUI) celloEditor(label, hint string, editor *widget.Editor) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(bodyText(ui.theme, label, mutedTextColor)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return outlinedInputField(gtx, ui.theme, editor, hint)
			}),
		)
	}
}

// celloLineLabel identifies a review target by its original CELLO line number, or as a prospective new line.
func celloLineLabel(line orders.CelloLine) string {
	if line.Number == 0 {
		return "new CELLO line"
	}
	return fmt.Sprintf("CELLO line %d", line.Number)
}

// celloLineValues presents optional quantity and per-piece cents without treating missing values as zero.
func celloLineValues(quantity, price *int64) string {
	qty, amount := "quantity unknown", "price unknown"
	if quantity != nil {
		qty = fmt.Sprintf("%d pieces", *quantity)
	}
	if price != nil {
		amount = "$" + orders.FormatCents(*price) + "/piece"
	}
	return qty + " · " + amount
}
