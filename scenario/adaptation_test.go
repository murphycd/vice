// scenario/adaptation_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scenario

import (
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// TestValidateCoordinationFixes verifies that a coordination fix the consuming
// facility can't match is reported at load rather than deriving an exit fix
// that nothing downstream matches.
func TestValidateCoordinationFixes(t *testing.T) {
	fa := &sim.FacilityAdaptation{
		SignificantPoints: map[string]sim.SignificantPoint{
			"BOSOX":  {ShortName: "BOX"},
			"ROBUCC": {},
			"PVD":    {},
		},
	}

	coordination := func(fixes ...string) *enroute.Coordination {
		var coordFixes []enroute.CoordFix
		for _, f := range fixes {
			coordFixes = append(coordFixes, enroute.CoordFix{Fix: f})
		}
		return &enroute.Coordination{
			ComputerID: "BOA",
			Coord: &enroute.ArtsCoordEntry{
				RouteBased: []enroute.RouteRule{{Type: "string", ID: "X", Fixes: coordFixes}},
				ZoneBased: []enroute.ZoneArea{{AreaID: "Z1",
					Departure: []enroute.ZoneEntry{{DefaultFix: fixes[0]}}}},
			},
		}
	}

	for _, tc := range []struct {
		name    string
		ec      *enroute.Coordination
		wantErr string
	}{
		{"adapted fixes are accepted", coordination("BOSOX", "ROBUCC", "PVD"), ""},
		{"an unadapted fix is reported", coordination("NTELL"), "NTELL"},
		{"no coordination adapted", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var e util.ErrorLogger
			validateCoordinationFixes(tc.ec, fa, "A90", &e)

			errs := slices.Collect(e.Errors())
			if tc.wantErr == "" {
				if len(errs) > 0 {
					t.Errorf("unexpected errors: %v", errs)
				}
				return
			}
			if len(errs) == 0 {
				t.Fatalf("no error reported for %s", tc.wantErr)
			}
			// The message must name the offending fix and locate it, so a
			// facility engineer can find it.
			for _, want := range []string{tc.wantErr, "A90", "arts_coordination[BOA]"} {
				if !strings.Contains(errs[0], want) {
					t.Errorf("error %q does not mention %q", errs[0], want)
				}
			}
		})
	}
}

// TestResolveNeighborHandoffs verifies that the receiving controllers of
// neighbor_handoffs are resolved to the neighbor's positions however they
// are written and that one the neighbor doesn't have is reported once.
func TestResolveNeighborHandoffs(t *testing.T) {
	sg := &Group{TRACON: "ZOB"}
	sg.FacilityConfig.HandoffIDs = []sim.HandoffID{
		{ID: "D21", StarsID: "DDD", SingleCharStarsID: "D"},
		{ID: "CLE", StarsID: "CCC", SingleCharStarsID: "C"},
		{ID: "ZAU", Prefix: "G"},
	}
	sg.FacilityConfig.ControlPositions = map[sim.TCP]*av.Controller{
		"1F":    {Position: "1F"}, // one of ZOB's own, not D21's
		"DDD1F": {FacilityIdentifier: "DDD", Position: "1F"},
		"DDD1P": {FacilityIdentifier: "DDD", Position: "1P"},
		"CCC2B": {FacilityIdentifier: "CCC", Position: "2B"},
		"G25":   {FacilityIdentifier: "G", Position: "25"},
	}
	stratum := func(tcp sim.TCP) sim.NeighborHandoffStratum {
		return sim.NeighborHandoffStratum{ReceivingController: tcp}
	}
	sg.FacilityConfig.FacilityAdaptation.NeighborHandoffs = map[string]*sim.NeighborHandoff{
		"D21": {
			Fixes: []sim.NeighborHandoffFix{{Fix: "TPGUN", ReceivingController: "1F"}},
			Areas: []sim.NeighborHandoffArea{{Strata: []sim.NeighborHandoffStratum{
				stratum("D1P"), stratum("DDD1F"), stratum("2B"), stratum("C2B"), stratum("9Z")}}},
		},
		"ZAU": {Areas: []sim.NeighborHandoffArea{{Strata: []sim.NeighborHandoffStratum{
			stratum("25"), stratum("G25")}}}},
	}

	var e util.ErrorLogger
	resolveNeighborHandoffs(sg, true, &e)

	d21 := sg.FacilityConfig.FacilityAdaptation.NeighborHandoffs["D21"]
	zau := sg.FacilityConfig.FacilityAdaptation.NeighborHandoffs["ZAU"]
	var got []sim.TCP
	got = append(got, d21.Fixes[0].ReceivingController)
	for _, st := range d21.Areas[0].Strata {
		got = append(got, st.ReceivingController)
	}
	for _, st := range zau.Areas[0].Strata {
		got = append(got, st.ReceivingController)
	}
	if want := []sim.TCP{"DDD1F", "DDD1P", "DDD1F", "2B", "C2B", "9Z", "G25", "G25"}; !slices.Equal(got, want) {
		t.Errorf("resolved to %v, want %v", got, want)
	}

	errs := slices.Collect(e.Errors())
	if len(errs) != 3 {
		t.Fatalf("got %d errors, want 3 (2B, C2B and 9Z): %v", len(errs), errs)
	}
	for i, tcp := range []string{"2B", "C2B", "9Z"} {
		for _, want := range []string{`"` + tcp + `"`, "ZOB", "neighbor_handoffs[D21]"} {
			if !strings.Contains(errs[i], want) {
				t.Errorf("error %q does not mention %q", errs[i], want)
			}
		}
	}

	// The other scenario groups of the facility don't report it again.
	var e2 util.ErrorLogger
	resolveNeighborHandoffs(sg, false, &e2)
	if e2.HaveErrors() {
		t.Errorf("reported again: %s", e2.String())
	}
}

// TestResolveHandoffRelays verifies that the controllers of handoff_relays
// are resolved to positions however they are written and that one that
// isn't a position is reported once.
func TestResolveHandoffRelays(t *testing.T) {
	sg := &Group{TRACON: "ZOB"}
	sg.FacilityConfig.HandoffIDs = []sim.HandoffID{{ID: "D21", StarsID: "DDD", SingleCharStarsID: "D"}}
	sg.FacilityConfig.ControlPositions = map[sim.TCP]*av.Controller{
		"70":    {Position: "70"},
		"DDD1E": {FacilityIdentifier: "DDD", Position: "1E"},
	}
	sg.FacilityConfig.FacilityAdaptation.HandoffRelays = []sim.HandoffRelay{
		{Controller: "D1E"}, {Controller: "DDD1E"}, {Controller: "70"}, {Controller: "9Z"},
	}

	var e util.ErrorLogger
	resolveHandoffRelays(sg, true, &e)

	var got []sim.TCP
	for _, r := range sg.FacilityConfig.FacilityAdaptation.HandoffRelays {
		got = append(got, r.Controller)
	}
	if want := []sim.TCP{"DDD1E", "DDD1E", "70", "9Z"}; !slices.Equal(got, want) {
		t.Errorf("resolved to %v, want %v", got, want)
	}
	errs := slices.Collect(e.Errors())
	if len(errs) != 1 {
		t.Fatalf("got %d errors, want 1 for 9Z: %v", len(errs), errs)
	}
	for _, want := range []string{`"9Z"`, "ZOB", "handoff_relays[3]"} {
		if !strings.Contains(errs[0], want) {
			t.Errorf("error %q does not mention %q", errs[0], want)
		}
	}

	// The other scenario groups of the facility don't report it again.
	var e2 util.ErrorLogger
	resolveHandoffRelays(sg, false, &e2)
	if e2.HaveErrors() {
		t.Errorf("reported again: %s", e2.String())
	}
}
