// sim/eramroute_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// ERAM's route leaves out points with no location, and passing one of its
// points moves it on past that point and any before it, but never past the
// last.
func TestERAMRoutePassed(t *testing.T) {
	r := makeERAMRoute([]av.Waypoint{
		{Fix: "ONE", Location: math.Point2LL{-73, 40}},
		{Fix: "NOWHERE"},
		{Fix: "TWO", Location: math.Point2LL{-73, 40.1}},
		{Fix: "THREE", Location: math.Point2LL{-73, 40.2}},
		{Fix: "KJFK", Location: math.Point2LL{-73, 40.3}},
	})
	check := func(step string, want ...string) {
		t.Helper()
		if got := util.MapSlice(r.Ahead(), func(wp av.Waypoint) string { return wp.Fix }); !slices.Equal(got, want) {
			t.Errorf("%s: route ahead is %v, want %v", step, got, want)
		}
	}

	check("start", "ONE", "TWO", "THREE", "KJFK")
	r.passed("ALPHA")
	check("passed a fix not on the route", "ONE", "TWO", "THREE", "KJFK")
	r.passed("TWO")
	check("passed TWO", "THREE", "KJFK")
	r.passed("ONE")
	check("passed ONE again", "THREE", "KJFK")
	r.passed("KJFK")
	check("passed KJFK", "KJFK")
}

// An aircraft's ERAM route is the route it has when it appears.
func TestAddAircraftERAMRoute(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	delete(s.Aircraft, ac.ADSBCallsign)
	ac.ERAMRoute = ERAMRoute{}

	s.addAircraft(*ac)
	if got := eramRouteFixes(s.Aircraft[ac.ADSBCallsign]); !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
		t.Errorf("ERAM's route is %v, want [ONE TWO THREE FOUR KJFK]", got)
	}
}

// ERAM's route moves on as the aircraft flies it.
func TestERAMRouteFollowsAircraft(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	s.STARSComputer = makeSTARSComputer("TEST")
	s.State.Center = flightPlanDirectOrigin // not culled
	ac.Nav.Perf = db.DB.AircraftPerformance["A320"]
	ac.Nav.FlightState.IAS, ac.Nav.FlightState.GS = 250, 250
	for range 3 * 60 {
		s.State.SimTime = s.State.SimTime.Add(time.Second)
		s.updateState()
		if routeFixes(ac)[0] != "ONE" {
			break
		}
	}
	if got := routeFixes(ac); got[0] != "TWO" {
		t.Fatalf("the aircraft's route is %v, past ONE", got)
	}
	if got := eramRouteFixes(ac); !slices.Equal(got, []string{"TWO", "THREE", "FOUR", "KJFK"}) {
		t.Errorf("ERAM's route ahead is %v, want [TWO THREE FOUR KJFK]", got)
	}
}
