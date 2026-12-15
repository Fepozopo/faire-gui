# faire-gui

A native desktop application for working with a Faire brand, built with Go and [Gio](https://gioui.org/).

`faire-gui` helps a brand manage saved Faire connections, verify brand details, work with locally cached orders, and export order data without placing credentials in application files or the local order database.

## What it does

- Saves Faire connections securely using the operating system credential store.
- Shows read-only Faire Brand Profile information for a selected connection.
- Provides a local-first Orders screen with status filters, local date sorting, search, selection, pagination, and detail views.
- Synchronizes orders from Faire in the background while keeping locally cached rows available.
- Moves selected orders to Processing with an expected ship date and supports fulfillment actions from order details.
- Supports an opt-in Sage 100 Shipping Data Entry integration for reviewing Faire orders and returning shipment results to Sage.
- Exports New, Backordered, or selected orders as CSV files, and can download packing slips for selected orders without creating a CSV.
- Reconciles Faire payout summaries with unpaid Sage invoices and exports matched cash receipts CSVs.
- Lets users delete or rebuild the connection-scoped local order cache.
- Checks for compatible application updates on startup or on demand.

Products and Customers are planned navigation surfaces. The desktop UI provides functional Orders, Payouts, Brand Profile, Connections, and Settings flows.

## Quick start

### Requirements

- Go **1.27.1** or the version declared in [`go.mod`](go.mod).
- macOS or Windows for the supported desktop and credential-store integrations.
- A Faire brand API token to create a direct-token connection in the app.

### Run the app

```sh
go run ./cmd/faire-gui
```

The app starts without an active connection. Use the sidebar to add or choose a saved connection, then open **Orders** or **Settings**.

### Run checks

```sh
gofmt -w application/*.go
go test ./...
go vet ./...
go test -race ./application ./internal/orderssync ./internal/ordersstore
```

Build release binaries for all supported targets with:

```sh
make all
```

## Connections and privacy

Connection metadata—such as a label, Faire brand ID, and authentication mode—is stored separately from credentials.

- Direct tokens and OAuth credential bundles are stored in macOS Keychain or Windows Credential Manager.
- Tokens entered in the app are masked and cleared from the input field before they are saved.
- The app can import a token from one environment variable explicitly named by the user; it never scans environment variables automatically.
- Credentials are not stored in SQLite, included in status messages, or written to logs.

The current UI supports creating direct-token connections. Existing OAuth connections can be viewed, edited, or deleted, but OAuth creation and reauthorization will be added with a future Authorization Code Grant flow.

## Orders and exports

Orders are designed to be useful even when a full sync is still running:

1. The app reads matching rows from the local, connection-scoped SQLite cache.
2. When a refresh is needed, it synchronizes with Faire in the background.
3. The visible table updates from the local cache after synchronization finishes.

This approach keeps the interface responsive and leaves useful cached rows visible if a later network request fails.

### Order data

The local cache is scoped to the selected saved connection. You can delete or rebuild one connection’s cached order data without affecting another connection.

Refreshing an individual order detail or looking up an order by display ID updates the local snapshot for that order. It does not change the list synchronization checkpoint.

### Fulfillment actions

- Select one or more orders and use **Edit ship date** to move them to Processing with a date chosen in the calendar. Orders that already have a requested ship date keep their existing requested and expected dates.
- Before an order has a shipment, its detail view can mark eligible variants out of stock. The update is sent as one confirmed batch, with a clear warning before submission.
- Before an order has a shipment, its detail view can add one or more packages with a supported carrier, tracking number, and label cost. Tracking links are opened only for supported official carrier sites.
- Existing shipments show **Reprint label** when Faire supplies a valid HTTPS shipping-label URL. The button opens the existing label in your browser for printing; it does not purchase or create another label. Use **Refresh order** to retrieve updated shipment information.
- Order details can link to an original order when one exists, and every successful remote change is written back to that order’s local snapshot.

### Sage 100 fulfillment

The optional Sage integration connects Sage 100 Shipping Data Entry to the running Faire GUI. A Sage Script Link script sends the active shipment and order details to the GUI, which finds the saved Faire connection from the Sage sales source and opens the matching order for review.

- The integration is disabled by default and must be enabled in **Settings** on the Windows user account running the GUI. The per-user `faire-gui/settings.json` file is created when a setting changes or a nonempty payout export succeeds; if it is absent, the integration stays disabled.
- Sage sends requests to the GUI over HTTP at `RMT01:18080`. The listener accepts requests only from the approved Sage workstation (`BSDC01`); the network firewall should also restrict this port to that workstation.
- The GUI can preselect safely matched Sage backordered items as unavailable. The user must explicitly confirm any Faire availability update.
- After a shipment is completed in Faire, the GUI returns typed tracking, package-item, and freight results. The Sage script validates the request and document identifiers, writes the result through Sage's business objects, then acknowledges whether writeback succeeded.
- If Sage writeback fails, the GUI retains recovery details so the result can be reviewed and retried. Sage remains responsible for writing Sage records.
- **Simulate label purchase (test)** exercises the result and Sage writeback flow with deterministic sample data; it does not call Faire or buy a label. Direct Faire label purchasing is not implemented.

The integration requires the Sage script and the GUI to use the same protocol. See [`sage/LaunchFaireFulfillment.vbs`](sage/LaunchFaireFulfillment.vbs), [`sage/FieldMappings.json`](sage/FieldMappings.json), [`sage/ShipCodes.json`](sage/ShipCodes.json), and [`sage/Packages.json`](sage/Packages.json) for the Sage bridge and its mapping/configuration data. The Windows firewall helper is [`scripts/Allow-FaireGuiSageFirewall.ps1`](scripts/Allow-FaireGuiSageFirewall.ps1).

### Payout cash receipts

Open **Payouts**, browse for a Faire payout summary CSV and a Sage invoices export CSV, then enter a required deposit description and check number. Only the comment is optional. **Export cash receipts CSV** writes `faire_cache_receipts_<timestamp>.csv` to Downloads. Each Faire `Order Number` is matched to a Sage `Customer PO No.` only when its Sage `Balance` is greater than zero. The output uses the Sage invoice number and amount, the Faire payout amount, and their difference as the discount. Duplicate open invoice POs or duplicate matched payouts stop the export rather than producing ambiguous receipts; zero matches create no file. No Faire connection is needed for this local workflow.

The headerless CSV columns are: batch number (`FAIRE`), deposit number, deposit date, deposit description, deposit amount, customer number (`0090671`), check number, invoice number, discount amount, and comment. Deposit dates use today's local date as `YYYYMMDD`. Deposit numbers use the three-digit day of year followed by a two-character sequence, advancing through `00`–`99`, then `0A`–`0Z`, `1A`–`1Z`, …, `9A`–`9Z`, then `A0`–`A9`, `B0`–`B9`, …, `Z0`–`Z9`, and finally `AA`–`AZ`, `BA`–`BZ`, …, `ZA`–`ZZ`. Successful exports persist the next sequence and full local date in the per-user `faire-gui/settings.json`, so later exports that day continue even after restarting the app (32 exported payouts use `00`–`31`; the next starts at `32`). A different local date starts at `00`. Failed exports and zero matches do not advance the sequence. More than 1,296 matched invoices across a day's exports fail the export without creating a CSV. Tracking is local to that user account, not shared between computers, and records CSV generation rather than Sage import completion. Use one running app instance for payout exports. The batch total appears only in the GUI status, not in the CSV.

On Windows, **Browse** opens the native Windows file picker directly; it does not start PowerShell or a console window.

### CSV and packing-slip exports

CSV exports are written to the current user’s Downloads directory. You can export New orders, Backordered orders, or rows selected in the table. CSV headers are optional.

**Include raw JSON** is off by default. When selected, the app saves a same-named `.json` file beside the CSV in a timestamped folder under the current user’s Downloads. The file is a JSON array of the original Faire order responses in request order: one entry per list page for New or Backordered exports, or one per order for selected exports. It includes fields not present in the CSV. It does not include CSV-only cello edits.

Packing-slip PDFs are an optional, explicit export choice. You can request them while exporting a CSV or use **Print packing slips** for selected rows without creating a CSV:

- An owner-only, timestamped Downloads folder is created for the requested artifacts.
- The folder contains one display-ID-based PDF per successfully downloaded order and, when merging succeeds, `all-packing-slips.pdf` containing those slips.
- PDFs are user-requested files, not cached application data.
- If one PDF fails, the CSV (when requested) and any successfully downloaded PDFs are retained.
- The app reports only safe success/failure counts rather than private order or API details.

#### BSC cello review

Copy the [starter `cello_policies.json`](features/orders/cello_policies.json) to a location the app can read, such as a local folder, a mounted shared drive, or a folder synced by Dropbox or Google Drive. On each user's machine, open **Settings → Cello policy file**, browse to the JSON file (or enter its absolute path), and select **Save and reload**. Web links aren't supported. The app reads the file on startup and when you select **Save and reload**; use that button or restart after editing the shared file. Keep all four JSON lists (`required_free`, `required_paid`, `manual_review`, and `usually_orders`), using `[]` for an empty list. An account can appear in only one list and names cannot be blank.

For brand `b_9yilp4yy`, all three CSV scopes require a loaded policy file. If none is configured or it can't be loaded on startup, BSC CSV exports are blocked until a valid file is loaded. Other brands and packing-slip-only downloads are unaffected. **Review cello** opens when an exported order matches a policy. Matching uses only the shipping company name, ignoring case and repeated or surrounding whitespace. Different names, spelling, or punctuation do not match; there is no retailer-ID lookup or fuzzy matching. Each matched order is reviewed independently, even if its values already look correct.

The review uses the fetched orders only; it makes no product catalog requests. It shows a compact total of ordered units and line count, excluding existing `CELLO` lines, rather than listing individual products. Ordered units can include boxes and non-card products, so this is not a card count or a recommended cello quantity. Check the order, then enter the number of individual cards that need sleeves. Boxed products, including the cards inside them, do not get sleeves.

Free accounts default to $0.00; paid accounts default to $0.25 on a new line or keep the existing per-piece price when usable. Manual review shows the account's special instructions. **Usually orders cello** is a reminder, not a requirement: it shows whether Faire included a `CELLO` line so you can follow up if needed. Manual and reminder accounts, and orders with multiple `CELLO` lines, are kept as received unless explicitly edited. Multiple lines can be edited or removed independently; the app does not combine them. Enter 0 to omit a line. Cancel writes no export files.

Approved changes affect only CSV item fields, not Faire, the local cache, reported payout/subtotal, or customer billing. Packing-slip PDFs come from Faire and do not reflect approved changes. `item_price` is the decimal price per piece, not quantity × price. Before rollout, verify the deployed Sage 100 import maps `CELLO` in units of one piece and retains the supplied unit price, including explicit zero. The repository does not contain the deployed import job.

## Architecture

The project separates desktop UI concerns from Faire API access, credential management, local storage, and synchronization.

```mermaid
flowchart TD
    Main[Application entry point]
    App[Desktop application]
    Connections[Saved connections]
    Orders[Orders feature]
    Store[Local Orders store]
    Sync[Orders synchronization]
    API[Faire API client]
    Credentials[OS credential store]
    Database[Connection-scoped SQLite]
    FaireAPI[Faire External API]

    Main --> App
    App --> Connections
    App --> Orders
    App --> Store
    App --> Sync
    App --> API
    Connections --> Credentials
    Store --> Database
    Sync --> Store
    Sync --> API
    API --> FaireAPI
```

| Directory                                      | Responsibility                                                                         |
| ---------------------------------------------- | -------------------------------------------------------------------------------------- |
| [`cmd/faire-gui`](cmd/faire-gui)               | Application entry point.                                                               |
| [`application`](application)                   | Gio desktop UI, navigation, feature coordination, and safe background-result handling. |
| [`features/orders`](features/orders)           | Orders presentation and export formatting without UI, database, or HTTP dependencies.  |
| [`internal/ordersstore`](internal/ordersstore) | SQLite schema, local queries, snapshots, and sync state.                               |
| [`internal/orderssync`](internal/orderssync)   | Faire order pagination, synchronization windows, and checkpoints.                      |
| [`connections`](connections)                   | Saved connection metadata and operating-system credential access.                      |
| [`faire`](faire)                               | Typed Faire API client and endpoint services.                                          |
| [`sage`](sage)                                 | Sage Script Link bridge, field mappings, package catalog, and Ship Via policy data.    |
| [`updater`](updater)                           | Release checks and platform-specific update installation.                              |

### A note about Gio

Gio redraws the interface on each frame, while controls such as editors, buttons, and lists keep their interaction state between frames.

To keep the desktop UI responsive and race-free:

- UI state and Gio widgets are updated only by the frame loop.
- Database, network, credential-store, and filesystem work runs in background goroutines.
- Background work returns safe values to the UI and requests another frame when it finishes.

This matters most in Orders, where a user might change a connection, filter, selected order, or export while background work is still running. The application ignores outdated results rather than letting an older request overwrite the newer screen state.

## Design principles

The project is intentionally conservative about abstractions:

- keep credentials in the operating system credential store;
- keep SQLite data scoped to a saved connection ID;
- keep API pagination and synchronization checkpoints in `internal/orderssync`;
- keep local storage in `internal/ordersstore`;
- keep the UI responsive by doing I/O outside the Gio frame loop; and
- favor small feature-specific components over generic task, repository, or database frameworks.

These boundaries make it easier to add future surfaces such as Products without coupling every feature to the desktop shell or the Orders implementation.

## Development

### Useful commands

```sh
# Run all tests.
go test ./...

# Check for common static issues.
go vet ./...

# Exercise the Orders-related concurrency paths.
go test -race ./application ./internal/orderssync ./internal/ordersstore

# Build all supported release binaries.
make all

# Remove generated binaries.
make clean
```

### Where to start reading the code

- [`cmd/faire-gui/main.go`](cmd/faire-gui/main.go) — program entry point.
- [`application/gio_runtime.go`](application/gio_runtime.go) — window event and frame loop.
- [`application/desktop_ui.go`](application/desktop_ui.go) — application shell.
- [`application/orders_controller.go`](application/orders_controller.go) — Orders background work and result coordination.
- [`application/orders_view_state.go`](application/orders_view_state.go) — persistent Orders controls and visible state.
- [`internal/orderssync/syncer.go`](internal/orderssync/syncer.go) — synchronization behavior.

When changing Orders, keep local-first loading, connection scoping, and stale-result protection intact. When changing synchronization, preserve the rule that only `internal/orderssync` owns remote cursor traversal and checkpoint writes.

## Dependencies

The direct dependencies are intentionally small:

| Dependency                                                               | Purpose                                |
| ------------------------------------------------------------------------ | -------------------------------------- |
| [`gioui.org`](https://gioui.org/)                                        | Native immediate-mode desktop UI.      |
| [`github.com/gpdf-dev/gpdf`](https://github.com/gpdf-dev/gpdf)           | Combines downloaded packing-slip PDFs. |
| [`github.com/zalando/go-keyring`](https://github.com/zalando/go-keyring) | Credential-store integration.          |
| [`modernc.org/sqlite`](https://pkg.go.dev/modernc.org/sqlite)            | Pure-Go connection-scoped order cache. |

See [`go.mod`](go.mod) and `go.sum` for the complete, versioned dependency set, including indirect module dependencies used by Gio, SQLite, and the platform credential integrations.

## Configuration

The typed `faire` client supports direct brand API tokens and OAuth credentials. The desktop app creates selected clients through `connections.Manager`, which keeps clients and credentials scoped to the selected saved connection.

For local development or direct client use, a direct token can be supplied through:

```sh
export FAIRE_ACCESS_TOKEN="your-brand-token"
```

The client sends this value only in the `X-FAIRE-ACCESS-TOKEN` header.

OAuth client configuration requires application credentials and an OAuth access token:

```sh
export FAIRE_APP_CREDENTIALS="base64(application-id:application-secret)"
export FAIRE_OAUTH_ACCESS_TOKEN="your-oauth-token"
```

Instead of `FAIRE_APP_CREDENTIALS`, set `FAIRE_APPLICATION_ID` and `FAIRE_APPLICATION_SECRET`; the client encodes them safely. `FAIRE_BASE_URL` is optional and is primarily useful for tests or a future non-production environment. See the typed client configuration in [`faire`](faire) for details.

## Releases and updates

[`internal/buildinfo/version.go`](internal/buildinfo/version.go) contains the application version.

Before publishing a release:

1. Update the version to the intended `MAJOR.MINOR.PATCH` value.
2. Create the corresponding GitHub Release tag, for example `v1.2.3`.
3. Run `make all`.
4. Upload the unarchived executables using the exact asset names below.

| Target        | Required release asset        |
| ------------- | ----------------------------- |
| Darwin ARM64  | `faire-gui_darwin_arm64`      |
| Windows ARM64 | `faire-gui_windows_arm64.exe` |
| Windows AMD64 | `faire-gui_windows_amd64.exe` |

The app checks GitHub’s latest stable release on startup and can check again through **Settings → Check for updates**. When an update is accepted, it downloads the matching executable and performs the appropriate platform-specific replacement/restart flow.

## License

This project is available under the [MIT License](LICENSE).
