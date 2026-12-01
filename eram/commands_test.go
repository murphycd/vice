// eram/commands_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"testing"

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
