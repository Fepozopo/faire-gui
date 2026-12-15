package application

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Fepozopo/faire-gui/faire"
)

// TestCelloPolicySettings verifies the Settings page saves a validated path, preserves other preferences,
// and reloads the external data on startup without enabling BSC exports on a file error.
func TestCelloPolicySettings(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("HOME", directory)
	t.Setenv("XDG_CONFIG_HOME", directory)
	t.Setenv("APPDATA", directory)
	config, err := settingsPath()
	if err != nil {
		t.Fatal(err)
	}
	checkpoint := payoutSequenceSettings{Date: "2026-01-01", NextSequence: 42}
	const initialSettings = `{"version":1,"sageFulfillment":{"enabled":true},"payoutSequence":{"date":"2026-01-01","nextSequence":42}}`
	if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(initialSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	policyPath := filepath.Join(directory, "Shared policies.json")
	const free = `{"required_free":["Shared Account"],"required_paid":[],"manual_review":[],"usually_orders":[]}`
	if err := os.WriteFile(policyPath, []byte(free), 0o600); err != nil {
		t.Fatal(err)
	}

	ui := newDesktopUI(t.Context(), func() {}, nil, nil, nil, "")
	// Submit an actual Gio frame in tests without opening a desktop window or a native picker.
	draw := func() {
		var ops op.Ops
		ui.Layout(layout.Context{Ops: &ops, Constraints: layout.Exact(image.Pt(900, 650)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}})
	}
	ui.settingsButton.Click()
	ui.settingsCelloPolicy.Click()
	draw()
	if ui.selectedTab != celloPolicyTab {
		t.Fatal("Settings did not open the cello policy page")
	}
	ui.celloPolicy.path.SetText(policyPath)
	ui.celloPolicy.save.Click()
	draw()
	ui.workers.Wait()
	ui.drainCelloPolicyResults()
	if ui.orders.celloPolicies == nil {
		t.Fatalf("saving did not load the policies: %q", ui.celloPolicy.status)
	}

	ui.celloPolicy.path.SetText(filepath.Join(directory, "invalid.json"))
	if err := os.WriteFile(ui.celloPolicy.path.Text(), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ui.celloPolicy.save.Click()
	draw()
	ui.workers.Wait()
	ui.drainCelloPolicyResults()
	if !strings.Contains(ui.celloPolicy.status, "unchanged") || ui.orders.celloPolicies == nil {
		t.Fatalf("invalid replacement did not keep the loaded policy: %q", ui.celloPolicy.status)
	}
	settings, err := loadSettingsFile(config)
	if err != nil || settings.CelloPolicyPath != policyPath || !settings.SageFulfillment.Enabled || settings.PayoutSequence != checkpoint {
		t.Fatalf("saved settings = (%+v, %v), want policy path %q and unchanged Sage and payout preferences", settings, err, policyPath)
	}

	const paid = `{"required_free":[],"required_paid":["Shared Account"],"manual_review":[],"usually_orders":[]}`
	if err := os.WriteFile(policyPath, []byte(paid), 0o600); err != nil {
		t.Fatal(err)
	}
	enabled, policy, err := loadStartupPreferences()
	if err != nil || !enabled || policy.err != nil || policy.policies == nil {
		t.Fatalf("startup did not load updated file or Sage setting: enabled=%t, policy=%+v, err=%v", enabled, policy, err)
	}
	source := []faire.Order{{Address: &faire.Address{CompanyName: faire.Ptr("Shared Account")}}}
	before, after := ui.orders.celloPolicies.Review(source), policy.policies.Review(source)
	if len(before) != 1 || before[0].Lines[0].ProposedPrice == nil || *before[0].Lines[0].ProposedPrice != 0 ||
		len(after) != 1 || after[0].Lines[0].ProposedPrice == nil || *after[0].Lines[0].ProposedPrice != 25 {
		t.Fatalf("reviews before/after editing = %+v / %+v, want one free and one paid proposal", before, after)
	}

	if err := os.Remove(policyPath); err != nil {
		t.Fatal(err)
	}
	enabled, policy, err = loadStartupPreferences()
	if err != nil || !enabled || policy.path != policyPath || policy.policies != nil || !errors.Is(policy.err, os.ErrNotExist) {
		t.Fatalf("startup after file removal: enabled=%t, policy=%+v, err=%v; want actionable policy error only", enabled, policy, err)
	}
	ui.preparingStartup = true
	ui.startupResults <- startupResult{celloPolicy: policy}
	ui.drainStartupResults()
	if ui.preparingStartup || ui.orders.celloPolicies != nil || ui.celloPolicy.path.Text() != policyPath || !strings.Contains(ui.celloPolicy.status, "blocked") {
		t.Fatalf("startup must leave Settings usable and block BSC exports: %q", ui.celloPolicy.status)
	}
}
