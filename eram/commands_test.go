// eram/commands_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"slices"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/sim"
)

// QP A acknowledges a flight's only point out to the user, or those from
// the sectors it names, and otherwise rejects as 5.1.5.11.2 describes.
func TestPointOutsToAcknowledge(t *testing.T) {
	InitCommands()
	h := makeTrackTestHarness()
	h.ctx.Client.State.Controllers = map[sim.ControlPosition]*av.Controller{
		"2B": {Position: "2B"}, "3C": {Position: "3C"}, "4D": {Position: "4D"},
	}
	trk := &sim.Track{RadarTrack: av.RadarTrack{ADSBCallsign: "AAL1"},
		FlightPlan: &sim.FlightPlan{ACID: "AAL1", CID: "101"}}
	h.addTrack(trk)

	for _, tc := range []struct {
		name      string
		pointOuts []sim.PointOut
		history   []sim.ControlPosition
		sectors   []string
		want      []sim.ControlPosition
		err       error
	}{
		{name: "one", pointOuts: []sim.PointOut{{FromController: "2B", ToController: "1A"}},
			want: []sim.ControlPosition{"2B"}},
		{name: "several", pointOuts: []sim.PointOut{{FromController: "2B", ToController: "1A"},
			{FromController: "3C", ToController: "1A"}}, err: ErrSectorIDRequired},
		{name: "named", pointOuts: []sim.PointOut{{FromController: "2B", ToController: "1A"},
			{FromController: "3C", ToController: "1A"}}, sectors: []string{"3C", "2B"},
			want: []sim.ControlPosition{"3C", "2B"}},
		{name: "named without one", pointOuts: []sim.PointOut{{FromController: "2B", ToController: "1A"}},
			sectors: []string{"4D"}, err: ErrPointOutNotFound},
		{name: "outbound only", pointOuts: []sim.PointOut{{FromController: "1A", ToController: "2B"}},
			err: ErrPointOutNotFound},
		{name: "acknowledged", history: []sim.ControlPosition{"1A"}, err: ErrNoUnacknowledgedPointOut},
	} {
		trk.FlightPlan.PointOuts, trk.FlightPlan.PointOutHistory = tc.pointOuts, tc.history
		from, err := h.ep.pointOutsToAcknowledge(h.ctx, trk, tc.sectors)
		if err != tc.err || !slices.Equal(from, tc.want) {
			t.Errorf("%s: got %v, error %v; want %v, error %v", tc.name, from, err, tc.want, tc.err)
		}
	}

	// With 1B consolidated to the user's TCW, the user is both the
	// initiator and the receiver of 1B's point out to 1A.
	h.ctx.Client.State.CurrentConsolidation["TCW1"].SecondaryTCPs = []sim.SecondaryTCP{{TCP: "1B"}}
	trk.FlightPlan.PointOuts = []sim.PointOut{{FromController: "1B", ToController: "1A"}}
	if _, err := h.ep.pointOutsToAcknowledge(h.ctx, trk, nil); err == nil || err.Error() != "REJECT - 1A AMBIGUOUS PO" {
		t.Errorf("consolidated initiator and receiver: got error %v, want REJECT - 1A AMBIGUOUS PO", err)
	}

	// The sector list leaves the FLID, which has the form of a sector ID,
	// for the track.
	h.ctx.Client.State.CurrentConsolidation["TCW1"].SecondaryTCPs = nil
	trk.FlightPlan.PointOutHistory = []sim.ControlPosition{"1A"}
	trk.FlightPlan.PointOuts = []sim.PointOut{{FromController: "2B", ToController: "1A"},
		{FromController: "3C", ToController: "1A"}}
	for cmd, want := range map[string]error{
		"QP A AAL1":       ErrSectorIDRequired,
		"QP A 4D AAL1":    ErrPointOutNotFound,
		"QP A 2B 4D /101": ErrPointOutNotFound,
	} {
		if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, cmd, nil, nil); err != want {
			t.Errorf("%s: got error %v, want %v", cmd, err, want)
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
