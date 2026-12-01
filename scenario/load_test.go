// scenario/load_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scenario

import (
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// TestLoadResources checks that the scenarios and facility configurations
// in the resources load without errors. Without it, a broken one is only
// caught when vice is launched.
func TestLoadResources(t *testing.T) {
	db.InitDB()
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	var e util.ErrorLogger
	Load(&e, lg)
	if e.HaveErrors() {
		t.Fatalf("loading the resources:\n%s", e.String())
	}
}

// TestLoadRereadsFacilityConfigs checks that every Load reads the facility
// configurations afresh, so that a reload picks up a file that was added to
// or removed from the overlay directory since the last one just as it does
// an edited file. The overlay's file is named in lowercase to check that it
// still replaces configurations/ZNY/ABE.json.
func TestLoadRereadsFacilityConfigs(t *testing.T) {
	if testing.Short() {
		t.Skip("loads every scenario three times")
	}

	db.InitDB()
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	installed, err := fs.ReadFile(util.GetResourcesFS(), "configurations/ZNY/ABE.json")
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(installed, &config); err != nil {
		t.Fatal(err)
	}
	config["disable_tfr_restriction_areas"] = json.RawMessage("true")
	contents, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	overlay := t.TempDir()
	if err := os.MkdirAll(filepath.Join(overlay, "configurations", "zny"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "configurations", "zny", "abe.json"), contents, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { util.SetResourcesOverlay("") })

	tfrAreasDisabled := func(overlayDir string) bool {
		util.SetResourcesOverlay(overlayDir)
		var e util.ErrorLogger
		tables := Load(&e, lg)
		if e.HaveErrors() {
			t.Fatalf("unexpected errors: %s", e.String())
		}
		for _, sg := range tables.Groups["ABE"] {
			return sg.FacilityConfig.DisableTFRRestrictionAreas
		}
		t.Fatal("no ABE scenario groups")
		return false
	}

	if tfrAreasDisabled("") {
		t.Fatal("the installed ABE configuration already disables TFR restriction areas")
	}
	if !tfrAreasDisabled(overlay) {
		t.Error("an overlay set after a load wasn't used")
	}
	if unread, err := util.UnreadOverlayFiles(); err != nil || len(unread) > 0 {
		t.Errorf("the load didn't read %v from the overlay (%v)", unread, err)
	}
	if tfrAreasDisabled("") {
		t.Error("an overlay was still used after it was removed")
	}
}

// TestNeighborOutsideFAAData verifies that a neighbor listing its positions
// in handoff_ids, such as Toronto Centre, gets them added under its prefix
// as center positions, and that neighbor_handoffs can name them.
func TestNeighborOutsideFAAData(t *testing.T) {
	sg := &Group{ARTCC: "ZOB"}
	sg.FacilityConfig.ControlPositions = map[sim.TCP]*av.Controller{"21": {Position: "21"}}
	sg.FacilityConfig.HandoffIDs = []sim.HandoffID{{ID: "ZYZ", Prefix: "O", ControlPositions: map[sim.TCP]*av.Controller{
		"KF": {Frequency: 135625, RadioName: "Toronto Centre"},
	}}}
	sg.FacilityConfig.FacilityAdaptation.NeighborHandoffs = map[string]*sim.NeighborHandoff{
		"ZYZ": {Areas: []sim.NeighborHandoffArea{{Strata: []sim.NeighborHandoffStratum{{ReceivingController: "KF"}}}}},
	}

	var e util.ErrorLogger
	loadNeighborControllers(makeFacilityConfigCache(), nil, sg, "ZYZ", sg.FacilityConfig.HandoffIDs, &e)
	resolveNeighborHandoffs(sg, true, &e)
	if e.HaveErrors() {
		t.Fatalf("unexpected errors: %s", e.String())
	}

	ctrl := sg.FacilityConfig.ControlPositions["OKF"]
	if ctrl == nil || ctrl.FacilityIdentifier != "O" || ctrl.Position != "KF" || !ctrl.ERAMFacility {
		t.Errorf("OKF is %+v, want Toronto's KF as a center position", ctrl)
	}
	if hid := sg.FacilityConfig.HandoffIDs[0]; hid.ControlPositions["KF"].FacilityIdentifier != "" {
		t.Error("the handoff_ids entry was changed")
	}
	if got := sg.FacilityConfig.FacilityAdaptation.NeighborHandoffs["ZYZ"].Areas[0].Strata[0].ReceivingController; got != "OKF" {
		t.Errorf("receiving controller resolved to %q, want OKF", got)
	}
}
