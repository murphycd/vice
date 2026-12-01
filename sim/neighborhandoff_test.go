// sim/neighborhandoff_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"encoding/json"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/util"
)

// neighborArea returns an area between two longitudes and two latitudes.
func neighborArea(name string, lon0, lat0, lon1, lat1 float32, strata ...NeighborHandoffStratum) NeighborHandoffArea {
	return NeighborHandoffArea{
		Name: name,
		Boundary: []av.ScenarioPoint2LL{
			{Point2LL: math.Point2LL{lon0, lat0}}, {Point2LL: math.Point2LL{lon1, lat0}},
			{Point2LL: math.Point2LL{lon1, lat1}}, {Point2LL: math.Point2LL{lon0, lat1}},
		},
		Strata: strata,
	}
}

// newNeighborHandoffTestSim returns a sim whose controllers can hand
// tracks to D21 and ZAU as a whole. D21 sends anything over TPGUN to 1F,
// and over BRWNZ only at 8,000 and above to 1E, and has a north area, 1P up to 110 and 1E from 120 to 170, and an east
// area, 1D and 1E. ZAU compares the interim altitude and has one area west
// of them, 25 up to 320 and 23 from 330.
func newNeighborHandoffTestSim() *Sim {
	s := newStripTestSim()
	for _, tcp := range []TCP{"DDD1D", "DDD1E", "DDD1F", "DDD1P", "G23", "G25"} {
		n := len(tcp) - 2
		s.ControlPositions[tcp] = &av.Controller{FacilityIdentifier: string(tcp[:n]), Position: string(tcp[n:])}
		s.State.Controllers[tcp] = &av.Controller{FacilityIdentifier: string(tcp[:n]), Position: string(tcp[n:])}
	}
	s.State.HandoffIDs = []HandoffID{
		{ID: "D21", StarsID: "DDD", SingleCharStarsID: "D"},
		{ID: "CLE", StarsID: "CCC", SingleCharStarsID: "C"},
		{ID: "ZAU", Prefix: "G"},
	}
	s.State.FacilityAdaptation.NeighborHandoffs = map[string]*NeighborHandoff{
		"D21": {
			Fixes: []NeighborHandoffFix{
				{Fix: "TPGUN", ReceivingController: "DDD1F"},
				{Fix: "BRWNZ", Altitude: [2]int{80, 600}, ReceivingController: "DDD1E"},
			},
			Areas: []NeighborHandoffArea{
				neighborArea("north", -83.3, 42.2, -82.7, 42.5,
					NeighborHandoffStratum{Altitude: [2]int{0, 110}, ReceivingController: "DDD1P"},
					NeighborHandoffStratum{Altitude: [2]int{120, 170}, ReceivingController: "DDD1E"}),
				neighborArea("east", -82.7, 41.8, -82.4, 42.2,
					NeighborHandoffStratum{Altitude: [2]int{0, 110}, ReceivingController: "DDD1D"},
					NeighborHandoffStratum{Altitude: [2]int{120, 170}, ReceivingController: "DDD1E"}),
			},
		},
		"ZAU": {
			AltitudeKind: NeighborHandoffInterimAltitude,
			Areas: []NeighborHandoffArea{
				neighborArea("west", -84.5, 41.8, -84.0, 42.4,
					NeighborHandoffStratum{Altitude: [2]int{0, 320}, ReceivingController: "G25"},
					NeighborHandoffStratum{Altitude: [2]int{330, 600}, ReceivingController: "G23"}),
			},
		},
	}
	return s
}

func TestHandoffTrackToNeighbor(t *testing.T) {
	type wp struct{ lon, lat float32 }
	for _, tc := range []struct {
		name           string
		to             string
		pos            wp
		dest           wp                   // where it lands, if that matters
		heading        math.MagneticHeading // the aircraft's
		assigned       *math.MagneticHeading
		pendingHeading *math.MagneticHeading
		route          []wp
		pendingRoute   []av.Waypoint
		fpRoute        string
		hard           int
		perceived      int
		block          [2]int
		interim        int
		want           TCP
	}{
		{name: "TPGUN in the filed route goes to 1F at any altitude", to: "D21", pos: wp{-82.55, 42.8},
			route: []wp{{-83.0, 42.35}}, fpRoute: "PSI J146 TPGUN.TPGUN2", hard: 24000, interim: 11000, want: "DDD1F"},
		{name: "TPGUN in a direct the pilot hasn't taken yet", to: "D21", pos: wp{-82.55, 42.8},
			route:        []wp{{-82.55, 42.0}},
			pendingRoute: []av.Waypoint{{Fix: "TPGUN", Location: math.Point2LL{-83.0, 42.35}}}, hard: 10000, want: "DDD1F"},
		{name: "BRWNZ in the route within its band goes to 1E", to: "D21", pos: wp{-82.55, 42.8},
			route: []wp{{-83.0, 42.35}}, fpRoute: "PCW BRWNZ", hard: 8000, want: "DDD1E"},
		{name: "BRWNZ in the route below its band goes by the areas", to: "D21", pos: wp{-82.55, 42.8},
			route: []wp{{-83.0, 42.35}}, fpRoute: "PCW BRWNZ", hard: 5000, want: "DDD1P"},
		{name: "entering the north area low", to: "D21", pos: wp{-82.55, 42.8},
			route: []wp{{-83.0, 42.35}}, hard: 10000, want: "DDD1P"},
		{name: "entering the north area high", to: "D21", pos: wp{-82.55, 42.8},
			route: []wp{{-83.0, 42.35}}, hard: 12000, want: "DDD1E"},
		{name: "the hard altitude, not the interim", to: "D21", pos: wp{-82.55, 42.8},
			route: []wp{{-83.0, 42.35}}, hard: 12000, interim: 10000, want: "DDD1E"},
		{name: "a block counts as its upper limit", to: "D21", pos: wp{-82.55, 42.8},
			route: []wp{{-83.0, 42.35}}, block: [2]int{10000, 12000}, want: "DDD1E"},
		{name: "descending via a STAR, the altitude the data block shows", to: "D21", pos: wp{-82.55, 42.8},
			route: []wp{{-83.0, 42.35}}, perceived: 12000, want: "DDD1E"},
		{name: "between strata goes to the nearer", to: "D21", pos: wp{-82.55, 42.8},
			route: []wp{{-83.0, 42.35}}, hard: 11400, want: "DDD1P"},
		{name: "an assigned heading instead of the route", to: "D21", pos: wp{-82.55, 42.8},
			assigned: new(math.MagneticHeading(180)), route: []wp{{-83.0, 42.35}}, hard: 10000, want: "DDD1D"},
		{name: "a heading the pilot hasn't taken yet", to: "D21", pos: wp{-82.55, 42.8},
			pendingHeading: new(math.MagneticHeading(180)), route: []wp{{-83.0, 42.35}}, hard: 10000, want: "DDD1D"},
		{name: "a direct the pilot hasn't taken yet", to: "D21", pos: wp{-82.55, 42.8},
			route:        []wp{{-82.55, 42.0}},
			pendingRoute: []av.Waypoint{{Fix: "XYZ", Location: math.Point2LL{-83.0, 42.35}}}, hard: 10000, want: "DDD1P"},
		{name: "a route ending on the boundary carries on into the area", to: "D21", pos: wp{-82.6, 41.5},
			route: []wp{{-83.0, 42.2}}, hard: 10000, want: "DDD1P"},
		{name: "a route ending short of the boundary carries on into the area", to: "D21", pos: wp{-82.6, 41.5},
			route: []wp{{-82.97, 42.1}}, hard: 10000, want: "DDD1P"},
		{name: "a route ending where it lands stops there", to: "D21", pos: wp{-82.6, 41.5},
			route: []wp{{-82.97, 42.1}}, dest: wp{-82.98, 42.11}, hard: 10000, want: "DDD1D"},
		{name: "no route ahead follows the present heading", to: "D21", pos: wp{-82.0, 42.0},
			heading: 270, hard: 10000, want: "DDD1D"},
		{name: "already in an area", to: "D21", pos: wp{-82.55, 42.0},
			route: []wp{{-83.0, 42.35}}, hard: 10000, want: "DDD1D"},
		{name: "entering no area gets the nearest", to: "D21", pos: wp{-82.0, 43.0},
			assigned: new(math.MagneticHeading(0)), hard: 10000, want: "DDD1P"},
		{name: "ZAU by the interim altitude", to: "ZAU", pos: wp{-83.5, 42.0},
			heading: 270, hard: 35000, interim: 32000, want: "G25"},
		{name: "ZAU by the hard altitude when there is no interim", to: "ZAU", pos: wp{-83.5, 42.0},
			heading: 270, hard: 35000, want: "G23"},
		{name: "ZAU by a block's upper limit", to: "ZAU", pos: wp{-83.5, 42.0},
			heading: 270, block: [2]int{31000, 33000}, want: "G23"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newNeighborHandoffTestSim()
			ac, fp := addStripTestDeparture(t, s, "2A")
			ac.Nav.FlightState.Position = math.Point2LL{tc.pos.lon, tc.pos.lat}
			ac.Nav.FlightState.NmPerLongitude = 44.6
			ac.Nav.FlightState.Heading = tc.heading
			ac.Nav.FlightState.ArrivalAirportLocation = math.Point2LL{tc.dest.lon, tc.dest.lat}
			ac.Nav.Heading.Assigned = tc.assigned
			ac.Nav.Waypoints = nil
			for _, p := range tc.route {
				ac.Nav.Waypoints = append(ac.Nav.Waypoints, av.Waypoint{Location: math.Point2LL{p.lon, p.lat}})
			}
			if tc.pendingHeading != nil || tc.pendingRoute != nil {
				ac.Nav.DeferredNavHeading = &nav.DeferredNavHeading{
					Heading: nav.Heading{Assigned: tc.pendingHeading}, Waypoints: tc.pendingRoute}
			}
			fp.Route = tc.fpRoute
			fp.AssignedAltitude = tc.hard
			fp.PerceivedAssigned = tc.perceived
			fp.AltitudeBlock = tc.block
			fp.InterimAlt = tc.interim

			if err := s.HandoffTrackToNeighbor("A", fp.ACID, tc.to); err != nil {
				t.Fatalf("HandoffTrackToNeighbor: %v", err)
			}
			if fp.HandoffController != tc.want {
				t.Errorf("handoff to %q, want %q", fp.HandoffController, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		name, tcw, to string
		squawk        av.Squawk // the aircraft's, if not the one assigned
		want          error
	}{
		{"a neighbor without neighbor_handoffs", "A", "CLE", 0, av.ErrNoController},
		{"an unknown neighbor", "A", "XYZ", 0, av.ErrNoController},
		{"a track someone else owns", "B", "D21", 0, av.ErrOtherControllerHasTrack},
		{"a beacon code mismatch", "A", "D21", 0o1234, ErrBeaconMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newNeighborHandoffTestSim()
			ac, fp := addStripTestDeparture(t, s, "2A")
			ac.Nav.FlightState.Position = math.Point2LL{-82.55, 42.0}
			fp.AssignedSquawk = 0o4321
			ac.Squawk = util.Select(tc.squawk != 0, tc.squawk, fp.AssignedSquawk)
			if err := s.HandoffTrackToNeighbor(TCW(tc.tcw), fp.ACID, tc.to); err != tc.want {
				t.Errorf("got error %v, want %v", err, tc.want)
			}
			if fp.HandoffController != "" {
				t.Errorf("handed off to %q", fp.HandoffController)
			}
		})
	}
}

func TestNeighborHandoffStratumDistance(t *testing.T) {
	st := NeighborHandoffStratum{Altitude: [2]int{120, 170}}
	for alt, want := range map[int]int{100: 20, 120: 0, 150: 0, 170: 0, 200: 30} {
		if got := st.distance(alt); got != want {
			t.Errorf("%d: got %d, want %d", alt, got, want)
		}
	}
}

func TestValidateNeighborHandoffs(t *testing.T) {
	good := func() *NeighborHandoff {
		return &NeighborHandoff{
			Fixes: []NeighborHandoffFix{{Fix: "TPGUN", ReceivingController: "1F"}},
			Areas: []NeighborHandoffArea{neighborArea("north", -83.3, 42.2, -82.7, 42.5,
				NeighborHandoffStratum{Altitude: [2]int{0, 110}, ReceivingController: "1P"})},
		}
	}
	same := func(nh *NeighborHandoff) *NeighborHandoff { return nh }
	for _, tc := range []struct {
		name   string
		id     string
		modify func(nh *NeighborHandoff) *NeighborHandoff
		want   string
	}{
		{"a good adaptation", "D21", same, ""},
		{"a facility not in handoff_ids", "D10", same, `"D10" is not in "handoff_ids"`},
		{"a null entry", "D21", func(*NeighborHandoff) *NeighborHandoff { return nil }, "no adaptation given"},
		{"an unknown altitude kind", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff { nh.AltitudeKind = "Hard"; return nh }, `not "Hard"`},
		{"an altitude kind in lower case", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff { nh.AltitudeKind = "interim"; return nh }, `not "interim"`},
		{"a fix given twice", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff { nh.Fixes = append(nh.Fixes, nh.Fixes[0]); return nh },
			`fixes[1]: "TPGUN" is given more than once for the same altitudes`},
		{"a fix twice, once with a band and once without", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff {
				nh.Fixes = append(nh.Fixes, NeighborHandoffFix{Fix: "TPGUN", Altitude: [2]int{0, 60}, ReceivingController: "1P"})
				return nh
			}, `fixes[1]: "TPGUN" is given more than once for the same altitudes`},
		{"a fix twice with bands that overlap", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff {
				nh.Fixes[0].Altitude = [2]int{80, 600}
				nh.Fixes = append(nh.Fixes, NeighborHandoffFix{Fix: "TPGUN", Altitude: [2]int{0, 80}, ReceivingController: "1P"})
				return nh
			}, `fixes[1]: "TPGUN" is given more than once for the same altitudes`},
		{"a fix twice with separate bands", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff {
				nh.Fixes[0].Altitude = [2]int{80, 600}
				nh.Fixes = append(nh.Fixes, NeighborHandoffFix{Fix: "TPGUN", Altitude: [2]int{0, 70}, ReceivingController: "1P"})
				return nh
			}, ""},
		{"a fix's band upside down", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff { nh.Fixes[0].Altitude = [2]int{600, 80}; return nh },
			`fixes[0]: lower end of "altitude" 600 above upper end 80`},
		{"a fix's band below 0", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff { nh.Fixes[0].Altitude = [2]int{-10, 80}; return nh },
			`fixes[0]: "altitude" -10 is below 0`},
		{"a fix in lower case", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff { nh.Fixes[0].Fix = "tpgun"; return nh }, `not "tpgun"`},
		{"a fix without a controller", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff { nh.Fixes[0].ReceivingController = ""; return nh },
			`fixes[0]: must provide "receiving_controller"`},
		{"no areas", "D21", func(nh *NeighborHandoff) *NeighborHandoff { nh.Areas = nil; return nh },
			`must provide "areas"`},
		{"a boundary of two points", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff { nh.Areas[0].Boundary = nh.Areas[0].Boundary[:2]; return nh },
			`at least 3 points in "boundary"`},
		{"no strata", "D21", func(nh *NeighborHandoff) *NeighborHandoff { nh.Areas[0].Strata = nil; return nh },
			`must provide "strata"`},
		{"a stratum upside down", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff { nh.Areas[0].Strata[0].Altitude = [2]int{110, 0}; return nh },
			`lower end of "altitude" 110 above upper end 0`},
		{"a stratum below 0", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff {
				nh.Areas[0].Strata[0].Altitude = [2]int{-10, 110}
				return nh
			},
			`"altitude" -10 is below 0`},
		{"strata that overlap", "D21",
			func(nh *NeighborHandoff) *NeighborHandoff {
				nh.Areas[0].Strata = append(nh.Areas[0].Strata,
					NeighborHandoffStratum{Altitude: [2]int{110, 170}, ReceivingController: "1E"})
				return nh
			}, `strata[1]: "altitude" overlaps strata[0]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fc := &FacilityConfig{HandoffIDs: []HandoffID{{ID: "D21", StarsID: "DDD", SingleCharStarsID: "D"}}}
			fc.FacilityAdaptation.NeighborHandoffs = map[string]*NeighborHandoff{tc.id: tc.modify(good())}
			var e util.ErrorLogger
			fc.validateNeighborHandoffs(&e)
			errs := e.String()
			if tc.want == "" {
				if e.HaveErrors() {
					t.Errorf("unexpected errors: %s", errs)
				}
				return
			}
			if !strings.Contains(errs, tc.want) || !strings.Contains(errs, "neighbor_handoffs["+tc.id+"]") {
				t.Errorf("errors %q don't report %q under neighbor_handoffs[%s]", errs, tc.want, tc.id)
			}
		})
	}
}

// The example in the facility engineering guide is read as documented.
func TestNeighborHandoffsDocumentedExample(t *testing.T) {
	const example = `{
    "D21": {
        "fixes": [
            { "fix": "TPGUN", "receiving_controller": "1F" }
        ],
        "areas": [
            {
                "name": "north",
                "boundary": [ "N042.30.00.000,W083.18.00.000", "N042.30.00.000,W082.42.00.000",
                              "N042.12.00.000,W082.42.00.000", "N042.12.00.000,W083.18.00.000" ],
                "strata": [
                    { "altitude": [0, 110], "receiving_controller": "1P" },
                    { "altitude": [120, 170], "receiving_controller": "1E" }
                ]
            }
        ]
    }
}`
	fc := &FacilityConfig{HandoffIDs: []HandoffID{{ID: "D21", StarsID: "DDD", SingleCharStarsID: "D"}}}
	if err := json.Unmarshal([]byte(example), &fc.FacilityAdaptation.NeighborHandoffs); err != nil {
		t.Fatal(err)
	}
	var e util.ErrorLogger
	fc.validateNeighborHandoffs(&e)
	if e.HaveErrors() {
		t.Fatalf("errors: %s", e.String())
	}
	d21 := fc.FacilityAdaptation.NeighborHandoffs["D21"]
	if d21.Fixes[0].ReceivingController != "1F" || len(d21.Areas[0].Boundary) != 4 ||
		d21.Areas[0].Strata[1].Altitude != [2]int{120, 170} || d21.Areas[0].Strata[1].ReceivingController != "1E" {
		t.Errorf("read as %+v", d21)
	}
}
