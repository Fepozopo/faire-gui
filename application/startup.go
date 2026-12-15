package application

import (
	"github.com/Fepozopo/faire-gui/connections"
	"github.com/Fepozopo/faire-gui/features/orders"
	"github.com/Fepozopo/faire-gui/internal/ordersstore"
)

// startupResult transfers prepared connections, Orders storage, and settings to Gio's frame goroutine.
// The UI owns the manager and store after receipt, applies the policy snapshot, and closes the store at shutdown.
type startupResult struct {
	manager                *connections.Manager
	connections            []connections.Connection
	store                  ordersstore.Store
	sageFulfillmentEnabled bool
	celloPolicy            celloPolicyResult
	status                 string
}

// startStartupPreparation loads settings, the configured cello policy file, connections, and local Orders storage and starts the first update check after Gio requests its first frame.
// It has no parameters or return value; it starts only once, and background work publishes safe values so only Gio's frame goroutine mutates UI state.
func (ui *DesktopUI) startStartupPreparation() {
	if ui.startupPreparationStarted {
		return
	}
	ui.startupPreparationStarted = true
	ui.preparingStartup = true
	ui.startUpdateCheck(false)
	ui.startWorker(func() {
		sageFulfillmentEnabled, celloPolicy, settingsErr := loadStartupPreferences()
		manager, savedConnections, startupStatus := loadSavedConnections(ui.ctx)
		if settingsErr != nil {
			startupStatus = startupStatus + " Sage fulfillment integration was left disabled because its setting could not be read."
		}
		store, storeErr := openOrdersStore(ui.ctx)
		if storeErr != nil {
			startupStatus = "Local order storage is unavailable. Close the app, resolve the local data issue, then reopen it."
		}
		ui.publishStartupResult(startupResult{
			manager:                manager,
			connections:            savedConnections,
			store:                  store,
			sageFulfillmentEnabled: sageFulfillmentEnabled,
			celloPolicy:            celloPolicy,
			status:                 startupStatus,
		})
	})
}

// loadStartupPreferences reads the per-user settings and the configured policy file, if present.
// It returns Sage's opt-in state, the policy load result, and any error reading application settings. A policy-specific failure leaves the Sage setting usable.
func loadStartupPreferences() (bool, celloPolicyResult, error) {
	path, err := settingsPath()
	if err != nil {
		return false, celloPolicyResult{err: err}, err
	}
	settings, err := loadSettingsFile(path)
	if err != nil {
		return false, celloPolicyResult{err: err}, err
	}
	policy := celloPolicyResult{path: settings.CelloPolicyPath}
	if policy.path != "" {
		policy.policies, policy.err = orders.LoadCelloPolicies(policy.path)
	}
	return settings.SageFulfillment.Enabled, policy, nil
}

// publishStartupResult sends a completed startup result unless shutdown began before the UI could own its Orders store.
// On cancellation before delivery, it closes result.store because the frame loop will not take ownership.
func (ui *DesktopUI) publishStartupResult(result startupResult) {
	if ui.ctx.Err() != nil {
		if result.store != nil {
			_ = result.store.Close()
		}
		return
	}
	select {
	case ui.startupResults <- result:
		ui.invalidate()
	case <-ui.ctx.Done():
		if result.store != nil {
			_ = result.store.Close()
		}
	}
}

// drainStartupResults applies prepared storage and settings on the Gio frame goroutine and makes the application interactive.
// It has no parameters or return value; it consumes every queued result, though production publishes exactly one result per application run.
func (ui *DesktopUI) drainStartupResults() {
	for {
		select {
		case result := <-ui.startupResults:
			ui.manager = result.manager
			ui.connections = result.connections
			ui.orders.manager = result.manager
			ui.orders.store = result.store
			ui.sageFulfillmentEnabled = result.sageFulfillmentEnabled
			ui.orders.celloPolicies = result.celloPolicy.policies
			ui.celloPolicy.path.SetText(result.celloPolicy.path)
			switch {
			case result.celloPolicy.err != nil:
				ui.celloPolicy.status = "BSC CSV exports are blocked. Could not load the cello policy: " + result.celloPolicy.err.Error()
			case result.celloPolicy.policies == nil:
				ui.celloPolicy.status = "Choose a policy file to enable BSC CSV exports."
			default:
				ui.celloPolicy.status = "Cello policy file loaded."
			}
			ui.status = result.status
			ui.preparingStartup = false
			ui.startSageFulfillmentListener()
		default:
			return
		}
	}
}
