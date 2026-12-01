// eram/commands_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"slices"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/sim"
)

// Every error ERAM has a code for is one a controller can provoke, so it must
// survive being reduced to its message in an RPC reply and come back as the
// same value; otherwise the scope falls back to FORMAT.
func TestERAMErrorsRoundTripOverRPC(t *testing.T) {
	if len(eramErrorRemap) == 0 {
		t.Fatal("no errors to check")
	}
	for err := range eramErrorRemap {
		if decoded := client.DecodeErrorMessage(err.Error()); decoded != err {
			t.Errorf("%q: decoded to %v, not the original error", err, decoded)
		}
	}
}

// setNeighborHandoffs gives the harness handoff ids for CLE, D21 and ZAU
// and neighbor_handoffs for D21 and ZAU but not CLE.
func setNeighborHandoffs(h *trackTestHarness) {
	h.ctx.Client.State.HandoffIDs = []sim.HandoffID{
		{ID: "CLE", StarsID: "CCC", SingleCharStarsID: "C", FieldEFormat: "OneLetterAndSubset"},
		{ID: "D21", StarsID: "DDD", SingleCharStarsID: "D", FieldEFormat: "OneLetterAndSubset"},
		{ID: "ZAU", Prefix: "G"},
	}
	h.ctx.Client.State.FacilityAdaptation.NeighborHandoffs = map[string]*sim.NeighborHandoff{
		"D21": {}, "ZAU": {},
	}
}

// A neighbor with neighbor_handoffs is named as a whole by its single
// character or full STARS id, or by its letter for a center.
func TestNeighborHandoffID(t *testing.T) {
	h := makeTrackTestHarness()
	setNeighborHandoffs(h)

	for id, want := range map[string]string{
		"D": "D21", "DDD": "D21", "G": "ZAU",
		"C": "", "CCC": "", "GGG": "", "DD": "", "1F": "", "D1F": "",
	} {
		hid, ok := neighborHandoffID(h.ctx, id)
		if ok != (want != "") || hid.ID != want {
			t.Errorf("%q: got %q %v, want %q", id, hid.ID, ok, want)
		}
	}
}

// A neighbor as a whole takes handoffs only: a point-out to it, or a
// handoff to a neighbor without neighbor_handoffs, names no sector.
func TestNeighborAsAWholeRefused(t *testing.T) {
	h := makeTrackTestHarness()
	setNeighborHandoffs(h)
	trk := &sim.Track{FlightPlan: &sim.FlightPlan{ACID: "AAL1", OwningTCW: "TCW1"}}

	if err := h.ep.pointOutTrack(h.ctx, trk, "DDD"); err != ErrSectorNotActive {
		t.Errorf("point-out to DDD: got %v, want %v", err, ErrSectorNotActive)
	}
	if err := h.ep.handoffTrack(h.ctx, trk, "C"); err != ErrSectorNotActive {
		t.Errorf("handoff to C: got %v, want %v", err, ErrSectorNotActive)
	}
}

// Toronto Centre is named as a whole by its letter, O, and its sectors by
// the letter and two letters, OKF.
func TestTorontoSectorIDs(t *testing.T) {
	h := makeTrackTestHarness()
	setNeighborHandoffs(h)
	h.ctx.Client.State.HandoffIDs = append(h.ctx.Client.State.HandoffIDs, sim.HandoffID{ID: "ZYZ", Prefix: "O"},
		sim.HandoffID{ID: "MDT", StarsID: "MDT", SingleCharStarsID: "M"})
	h.ctx.Client.State.FacilityAdaptation.NeighborHandoffs["ZYZ"] = &sim.NeighborHandoff{}
	h.ctx.Client.State.Controllers = map[sim.ControlPosition]*av.Controller{
		"OKF":   {FacilityIdentifier: "O", Position: "KF", ERAMFacility: true},
		"MDTHL": {FacilityIdentifier: "MDT", Position: "HL"}, // a tower, MHL
	}

	if hid, ok := neighborHandoffID(h.ctx, "O"); !ok || hid.ID != "ZYZ" {
		t.Errorf("O: got %q %v, want ZYZ", hid.ID, ok)
	}
	if ctrl, err := h.ep.lookupControllerForID(h.ctx, "OKF"); err != nil || ctrl == nil || ctrl.Position != "KF" {
		t.Errorf("OKF: got %+v, %v", ctrl, err)
	}

	p := &sectorIDParser{}
	for text, ok := range map[string]bool{"OKF AAL1": true, "O AAL1": true, "OXX AAL1": false, "MHL AAL1": false} {
		if _, _, got, err := p.Parse(h.ep, h.ctx, nil, text); err != nil || got != ok {
			t.Errorf("%q: got ok %v error %v, want ok %v", text, got, err, ok)
		}
	}

	// QP A takes a list of sectors, which ends at the first that isn't one.
	lp := &sectorIDListParser{}
	if v, rest, ok, err := lp.Parse(h.ep, h.ctx, nil, "OKF 1F MHL"); err != nil || !ok ||
		!slices.Equal(v.([]string), []string{"OKF", "1F"}) || rest != " MHL" {
		t.Errorf("OKF 1F MHL: got %v %q ok %v error %v", v, rest, ok, err)
	}
}
