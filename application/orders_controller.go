package application

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Fepozopo/faire-gui/connections"
	"github.com/Fepozopo/faire-gui/faire"
	"github.com/Fepozopo/faire-gui/features/orders"
	"github.com/Fepozopo/faire-gui/internal/ordersstore"
	"github.com/Fepozopo/faire-gui/internal/orderssync"
)

// ordersLoadKind identifies one user-visible local-read or synchronization operation.
type ordersLoadKind uint8

const (
	// ordersLoadInitial reads local data and restores a retained boundary when the Orders screen opens.
	ordersLoadInitial ordersLoadKind = iota
	// ordersLoadNextPage appends one local SQLite page without synchronization.
	ordersLoadNextPage
	// ordersLoadConnectionRefresh synchronizes immediately after the user selects a saved connection.
	ordersLoadConnectionRefresh
	// ordersLoadManualRefresh expands retained history from the selected boundary.
	ordersLoadManualRefresh
	// ordersLoadLocalOnly reloads the current local query without contacting Faire.
	ordersLoadLocalOnly
	// ordersLoadRebuild refreshes an active connection from its explicitly reset history boundary after local data is deleted.
	ordersLoadRebuild
	// ordersLoadInactiveRebuild performs an inactive connection's ordinary bootstrap after local data is deleted.
	ordersLoadInactiveRebuild
)

// ordersLoadRequest is immutable worker input captured on the Gio frame goroutine before work starts.
// State contains only presentation query values, while ConnectionID scopes all storage and credential access.
type ordersLoadRequest struct {
	RequestID       uint64
	ConnectionID    string
	State           orders.State
	Kind            ordersLoadKind
	RestoreBoundary bool
}

// ordersController owns Orders dependencies, asynchronous coordination, request identities, and presentation state.
// Its workers capture immutable requests and publish safe value results; frame-loop callers alone mutate view.
type ordersController struct {
	ctx     context.Context
	store   ordersstore.Store
	manager *connections.Manager
	workers *sync.WaitGroup
	view    ordersViewState

	loadResults         chan orderLoadResult
	detailResults       chan orderDetailResult
	shipmentResults     chan shipmentSubmissionResult
	availabilityResults chan itemAvailabilityResult
	processingResults   chan orderProcessingResult
	exportResults       chan orderExportResult
	dataActionResults   chan ordersDataActionEvent
	invalidate          func()

	loadRequestID          uint64
	detailRequestID        uint64
	shipmentRequestID      uint64
	availabilityRequestID  uint64
	processingRequestID    uint64
	exportRequestID        uint64
	dataStatusRequestID    uint64
	dataActionConnectionID string
}

// newOrdersController constructs one feature-owned Orders component for a DesktopUI lifetime.
// ctx defines worker cancellation, store scopes local persistence, manager constructs authenticated clients by connection ID, workers tracks owned asynchronous work for shutdown, and invalidate requests a safe redraw after a result is queued.
func newOrdersController(ctx context.Context, store ordersstore.Store, manager *connections.Manager, workers *sync.WaitGroup, invalidate func()) *ordersController {
	return &ordersController{
		ctx:                 ctx,
		store:               store,
		manager:             manager,
		workers:             workers,
		view:                newOrdersViewState(),
		loadResults:         make(chan orderLoadResult, 4),
		detailResults:       make(chan orderDetailResult, 2),
		shipmentResults:     make(chan shipmentSubmissionResult, 1),
		availabilityResults: make(chan itemAvailabilityResult, 1),
		processingResults:   make(chan orderProcessingResult, 1),
		exportResults:       make(chan orderExportResult, 1),
		dataActionResults:   make(chan ordersDataActionEvent, 2),
		invalidate:          invalidate,
	}
}

// startWorker runs work as controller-owned asynchronous work that DesktopUI shutdown will cancel and drain.
// work must publish results rather than mutate controller view state, and it has no return value because it completes through controller channels.
func (controller *ordersController) startWorker(work func()) {
	controller.workers.Add(1)
	go func() {
		defer controller.workers.Done()
		work()
	}()
}

var (
	// errOrdersManagerUnavailable keeps the worker's absent-manager path distinguishable without exposing credentials.
	errOrdersManagerUnavailable = errors.New("orders manager unavailable")
	// errInvalidHistoryBoundary keeps date validation at the application boundary rather than leaking parse details.
	errInvalidHistoryBoundary = errors.New("invalid history boundary")
)

// ordersDataActionEvent reports safe progress or completion for one connection-scoped local-data action.
// It contains only a connection ID and user-safe status, never cached snapshots, credentials, or transport details.
type ordersDataActionEvent struct {
	ConnectionID string
	Status       string
	Done         bool
}

// publishDataAction sends a safe cross-feature local-data event unless application shutdown has begun.
func (controller *ordersController) publishDataAction(event ordersDataActionEvent) {
	select {
	case controller.dataActionResults <- event:
	case <-controller.ctx.Done():
		return
	}
	if controller.invalidate != nil {
		controller.invalidate()
	}
}

// lookupAndPersistOrder reads a local display-ID match or fetches and stores one remote order without advancing the list checkpoint.
// Every published value is a safe list presentation result, never the fetched private snapshot.
func (controller *ordersController) lookupAndPersistOrder(requestID uint64, connectionID, displayID string, orderID faire.OrderID) {
	local, err := controller.store.FindByDisplayID(controller.ctx, connectionID, displayID)
	if err == nil {
		result := orderLoadResult{RequestID: requestID, Rows: localRows([]ordersstore.LocalRow{local}), Status: "Showing the matching locally stored order.", ApplyRows: true}
		controller.publishLoadResult(attachNewOrdersCount(controller.ctx, controller.store, connectionID, result))
		return
	}
	if !errors.Is(err, ordersstore.ErrNotFound) {
		controller.publishLoadResult(orderLoadResult{RequestID: requestID, Status: ordersStorageErrorMessage(err)})
		return
	}
	if controller.manager == nil {
		controller.publishLoadResult(orderLoadResult{RequestID: requestID, Status: "Order was not found locally and saved connections are unavailable."})
		return
	}
	client, _, err := controller.manager.Client(controller.ctx, connectionID, connections.ClientOptions{})
	if err != nil {
		controller.publishLoadResult(orderLoadResult{RequestID: requestID, Status: ordersLoadErrorMessage(err)})
		return
	}
	order, err := client.Orders.Get(controller.ctx, orderID)
	if err != nil {
		controller.publishLoadResult(orderLoadResult{RequestID: requestID, Status: ordersLoadErrorMessage(err)})
		return
	}
	_, err = controller.persistRemoteOrder(connectionID, order)
	if err != nil {
		controller.publishLoadResult(orderLoadResult{RequestID: requestID, Status: "Order was retrieved but could not be stored locally. Try again later."})
		return
	}
	result := orderLoadResult{RequestID: requestID, Rows: []orders.Row{orders.PresentRow(*order)}, Status: "Showing the matching order.", ApplyRows: true}
	controller.publishLoadResult(attachNewOrdersCount(controller.ctx, controller.store, connectionID, result))
}

// refreshAndPersistDetail fetches and stores one selected order without advancing the list checkpoint.
// It publishes only a typed detail model and a safe New-order count to the frame loop.
func (controller *ordersController) refreshAndPersistDetail(requestID uint64, connectionID string, orderID faire.OrderID) {
	client, _, err := controller.manager.Client(controller.ctx, connectionID, connections.ClientOptions{})
	if err != nil {
		controller.publishOrderDetailResult(orderDetailResult{RequestID: requestID, ConnectionID: connectionID, OrderID: orderID, Status: ordersLoadErrorMessage(err)})
		return
	}
	order, err := client.Orders.Get(controller.ctx, orderID)
	if err != nil {
		controller.publishOrderDetailResult(orderDetailResult{RequestID: requestID, ConnectionID: connectionID, OrderID: orderID, Status: ordersLoadErrorMessage(err)})
		return
	}
	record, err := controller.persistRemoteOrder(connectionID, order)
	if err != nil {
		controller.publishOrderDetailResult(orderDetailResult{RequestID: requestID, ConnectionID: connectionID, OrderID: orderID, Status: ordersStorageErrorMessage(err)})
		return
	}
	result := orderDetailResult{RequestID: requestID, ConnectionID: connectionID, OrderID: orderID, Detail: orders.PresentDetail(*order, record.SyncedAtUTC)}
	if count, found := newOrdersCount(controller.ctx, controller.store, connectionID); found {
		result.NewOrdersCount = count
		result.ApplyNewOrdersCount = true
	}
	controller.publishOrderDetailResult(result)
}

// persistRemoteOrder projects and stores one directly fetched order without touching synchronization checkpoints.
// connectionID scopes the private snapshot, order supplies the fetched value, and the returned record provides its local sync timestamp for detail presentation.
func (controller *ordersController) persistRemoteOrder(connectionID string, order *faire.Order) (ordersstore.OrderRecord, error) {
	if order == nil {
		return ordersstore.OrderRecord{}, errors.New("missing remote order")
	}
	record, err := orderssync.RecordFromOrder(connectionID, *order, time.Now().UTC())
	if err != nil {
		return ordersstore.OrderRecord{}, err
	}
	if err := controller.store.UpsertOrders(controller.ctx, []ordersstore.OrderRecord{record}); err != nil {
		return ordersstore.OrderRecord{}, err
	}
	return record, nil
}

// publishOrderDetailResult sends a typed detail result unless application shutdown has begun.
func (controller *ordersController) publishOrderDetailResult(result orderDetailResult) {
	select {
	case controller.detailResults <- result:
	case <-controller.ctx.Done():
		return
	}
	if controller.invalidate != nil {
		controller.invalidate()
	}
}

// publishShipmentResult sends one shipment-submission outcome unless application shutdown has begun.
// Results contain only display-safe order detail or status text and are applied exclusively by the frame goroutine.
func (controller *ordersController) publishShipmentResult(result shipmentSubmissionResult) {
	select {
	case controller.shipmentResults <- result:
	case <-controller.ctx.Done():
		return
	}
	if controller.invalidate != nil {
		controller.invalidate()
	}
}

// publishItemAvailabilityResult sends one availability-submission outcome unless application shutdown has begun.
// Results contain only display-safe order detail or status text and are applied exclusively by the frame goroutine.
func (controller *ordersController) publishItemAvailabilityResult(result itemAvailabilityResult) {
	select {
	case controller.availabilityResults <- result:
	case <-controller.ctx.Done():
		return
	}
	if controller.invalidate != nil {
		controller.invalidate()
	}
}

// drainLoadResults validates and applies the latest load result on the Gio frame goroutine.
// It returns a matching local-data status for the shell to mirror in Brand Profile without exposing Orders internals.
func (controller *ordersController) drainLoadResults(activeConnectionID string) (string, bool) {
	var dataStatus string
	applyDataStatus := false
	for {
		select {
		case result := <-controller.loadResults:
			if result.RequestID != controller.loadRequestID {
				continue
			}
			if result.RequestID == controller.dataStatusRequestID {
				dataStatus, applyDataStatus = result.Status, true
				if !result.KeepLoading {
					controller.dataStatusRequestID = 0
					if controller.dataActionConnectionID == activeConnectionID {
						controller.dataActionConnectionID = ""
					}
				}
			}
			controller.view.state.Loading = result.KeepLoading
			if result.ApplyNewOrdersCount {
				controller.view.newCount = result.NewOrdersCount
			}
			if !result.ApplyRows {
				controller.view.state.Status = result.Status
				continue
			}
			if result.ApplyBoundary {
				controller.view.state.Query.UpdatedAtMin = result.UpdatedAtMin
				controller.view.updatedAt.SetText(historyBoundaryInput(result.UpdatedAtMin))
				controller.view.historyBoundaryKnown = true
			}
			if controller.view.searchActive {
				controller.view.state.Rows = result.Rows
				controller.view.state.Cursor = ""
			} else if result.Append {
				controller.view.state.Rows = append(controller.view.state.Rows, result.Rows...)
				controller.view.state.Cursor = result.Cursor
			} else {
				controller.view.state.Rows = result.Rows
				controller.view.state.Cursor = result.Cursor
			}
			controller.view.state.Loaded = true
			controller.view.state.Status = result.Status
		default:
			return dataStatus, applyDataStatus
		}
	}
}

// publishOrderProcessingResult sends one bulk processing outcome unless application shutdown has begun.
// Results contain only safe status text, successful IDs, and table presentation rows for the Gio frame goroutine.
func (controller *ordersController) publishOrderProcessingResult(result orderProcessingResult) {
	select {
	case controller.processingResults <- result:
	case <-controller.ctx.Done():
		return
	}
	if controller.invalidate != nil {
		controller.invalidate()
	}
}

// drainProcessingResults applies only the latest active-connection bulk processing result to retained Orders state.
// Successfully processed orders leave the selection while failures remain selected so the user can correct or retry them.
func (controller *ordersController) drainProcessingResults(activeConnectionID string) {
	for {
		select {
		case result := <-controller.processingResults:
			if result.RequestID != controller.processingRequestID || result.ConnectionID != activeConnectionID {
				continue
			}
			controller.view.processingOrders = false
			for _, orderID := range result.ProcessedIDs {
				delete(controller.view.state.SelectedIDs, orderID)
			}
			for index, row := range controller.view.state.Rows {
				if replacement, found := result.Rows[row.ID]; found {
					controller.view.state.Rows[index] = replacement
				}
			}
			controller.view.state.Status = result.Status
		default:
			return
		}
	}
}

// drainExportResults accepts only results for the current export request and presents a pending review or the final artifact outcome.
// It runs on the frame goroutine; a pending review keeps the export active until confirmation or cancellation.
func (controller *ordersController) drainExportResults() {
	for {
		select {
		case result := <-controller.exportResults:
			if result.RequestID != controller.exportRequestID {
				continue
			}
			controller.view.state.Status = result.Status
			if result.CelloReview != nil {
				controller.view.celloReview = newCelloReviewDialog(result.CelloReview)
				continue
			}
			controller.view.exporting = false
			if result.Blocked {
				controller.view.csvExportBlockedOpen = true
			}
			if result.Completed {
				controller.view.csvExportCompletedFile = result.Filename
				controller.view.packingSlipExportFolder = result.PackingSlipFolder
				controller.view.packingSlipExportCount = result.PackingSlipCount
				controller.view.packingSlipExportFailure = result.PackingSlipFailures
				controller.view.packingSlipExportCombined = result.PackingSlipCombined
				controller.view.csvExportCompletedOpen = true
			}
		default:
			return
		}
	}
}

// drainDetailResults accepts only results for the current detail request, connection, and selected order.
// It runs on the frame goroutine and therefore may update the Orders view state and Gio-facing detail status.
func (controller *ordersController) drainDetailResults(activeConnectionID string) {
	for {
		select {
		case result := <-controller.detailResults:
			if result.RequestID != controller.detailRequestID || result.ConnectionID != activeConnectionID || result.OrderID != controller.view.orderDetailID {
				continue
			}
			controller.view.orderDetailLoading = false
			if result.ApplyNewOrdersCount {
				controller.view.newCount = result.NewOrdersCount
			}
			if result.Status != "" {
				controller.view.orderDetailStatus = result.Status
				continue
			}
			controller.view.orderDetail = result.Detail
			controller.view.orderDetailStatus = "Showing locally stored order details."
		default:
			return
		}
	}
}

// drainShipmentResults applies a current submission result and preserves form data when Faire rejected it.
// It runs on the frame goroutine so package controls are cleared only after the returned order was persisted successfully.
func (controller *ordersController) drainShipmentResults(activeConnectionID string) (shipmentSubmissionResult, bool) {
	for {
		select {
		case result := <-controller.shipmentResults:
			if result.RequestID != controller.shipmentRequestID || result.ConnectionID != activeConnectionID || result.OrderID != controller.view.orderDetailID {
				continue
			}
			controller.view.shipmentSubmitting = false
			if result.ApplyNewOrdersCount {
				controller.view.newCount = result.NewOrdersCount
			}
			if result.Status != "" {
				controller.view.orderDetailStatus = result.Status
				continue
			}
			controller.view.orderDetail = result.Detail
			controller.view.orderDetailStatus = "Shipment information was added."
			controller.view.resetShipmentForm()
			return result, true
		default:
			return shipmentSubmissionResult{}, false
		}
	}
}

// drainItemAvailabilityResults applies only the latest availability result for the active order and connection.
// Failed updates retain the local draft for retry, while a persisted success replaces the detail and clears that draft.
func (controller *ordersController) drainItemAvailabilityResults(activeConnectionID string) bool {
	succeeded := false
	for {
		select {
		case result := <-controller.availabilityResults:
			if result.RequestID != controller.availabilityRequestID || result.ConnectionID != activeConnectionID || result.OrderID != controller.view.orderDetailID {
				continue
			}
			controller.view.availabilitySubmitting = false
			if result.ApplyNewOrdersCount {
				controller.view.newCount = result.NewOrdersCount
			}
			if result.Status != "" {
				controller.view.orderDetailStatus = result.Status
				continue
			}
			controller.view.orderDetail = result.Detail
			controller.view.orderDetailStatus = "Item availability was updated."
			controller.view.resetPendingUnavailable()
			succeeded = true
		default:
			return succeeded
		}
	}
}

// startActiveDataAction deletes the active connection's local cache and optionally starts its named rebuild operation.
// request was captured on the frame goroutine and its results remain subject to normal request-ID validation.
func (controller *ordersController) startActiveDataAction(request ordersLoadRequest, rebuild bool) {
	controller.startWorker(func() {
		if err := controller.store.DeleteConnectionData(controller.ctx, request.ConnectionID); err != nil {
			controller.publishLoadResult(orderLoadResult{RequestID: request.RequestID, Status: ordersStorageErrorMessage(err)})
			return
		}
		if !rebuild {
			controller.publishLoadResult(orderLoadResult{RequestID: request.RequestID, Status: "Deleted locally stored order data for this connection.", ApplyNewOrdersCount: true})
			return
		}
		controller.loadAndMaybeSync(request)
	})
}

// startInactiveDataAction deletes one inactive connection's local cache and optionally rebuilds it in a worker.
// It emits a safe completion event for the shell and deliberately never publishes table rows for that inactive connection.
func (controller *ordersController) startInactiveDataAction(connectionID string, rebuild bool) {
	controller.startWorker(func() {
		if err := controller.store.DeleteConnectionData(controller.ctx, connectionID); err != nil {
			controller.publishDataAction(ordersDataActionEvent{ConnectionID: connectionID, Status: ordersStorageErrorMessage(err), Done: true})
			return
		}
		if !rebuild {
			controller.publishDataAction(ordersDataActionEvent{ConnectionID: connectionID, Status: "Deleted locally stored order data for this connection.", Done: true})
			return
		}
		_, err := controller.syncConnection(ordersLoadRequest{ConnectionID: connectionID, Kind: ordersLoadInactiveRebuild})
		if errors.Is(err, errOrdersManagerUnavailable) {
			controller.publishDataAction(ordersDataActionEvent{ConnectionID: connectionID, Status: "Saved connections are unavailable. Local order data was deleted but could not be rebuilt.", Done: true})
			return
		}
		if err != nil {
			controller.publishDataAction(ordersDataActionEvent{ConnectionID: connectionID, Status: ordersLoadErrorMessage(err), Done: true})
			return
		}
		controller.publishDataAction(ordersDataActionEvent{ConnectionID: connectionID, Status: "Local order data was rebuilt for this connection.", Done: true})
	})
}

// syncConnection constructs the authenticated client and syncer for one immutable request, then runs its selected synchronization.
// It returns only the safe summary or original error so UI code retains existing credential-safe status mapping.
func (controller *ordersController) syncConnection(request ordersLoadRequest) (orderssync.Summary, error) {
	if controller.manager == nil {
		return orderssync.Summary{}, errOrdersManagerUnavailable
	}
	client, _, err := controller.manager.Client(controller.ctx, request.ConnectionID, connections.ClientOptions{})
	if err != nil {
		return orderssync.Summary{}, err
	}
	syncer, err := orderssync.New(controller.store, orderssync.SourceFunc(client.Orders.List), orderssync.Config{})
	if err != nil {
		return orderssync.Summary{}, err
	}
	if request.Kind == ordersLoadManualRefresh || request.Kind == ordersLoadRebuild {
		boundary, err := time.Parse(time.RFC3339Nano, request.State.Query.UpdatedAtMin)
		if err != nil {
			return orderssync.Summary{}, errInvalidHistoryBoundary
		}
		return syncer.SyncFromUpdatedAt(controller.ctx, request.ConnectionID, boundary)
	}
	return syncer.Sync(controller.ctx, request.ConnectionID)
}
