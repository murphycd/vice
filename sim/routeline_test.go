// sim/routeline_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"testing"

	"github.com/mmp/vice/math"
)

// The test route runs south from 5nm south of the aircraft: ONE, then a
// mile on to each of TWO, THREE, FOUR and KJFK.

// TestRouteLineStartOffRoute checks that the start of the route line keeps
// to the route at the ground speed when the aircraft is vectored off it,
// and passes a fix the aircraft never reaches.
func TestRouteLineStartOffRoute(t *testing.T) {
	_, ac := makeFlightPlanDirectSim()
	route := routePoints(ac)
	ac.updateRouteLineStart(1. / 3600) // first sight: at the target
	if ac.RouteLine.Pos != ac.Nav.FlightState.Position || len(ac.RouteLine.Ahead) != len(route) {
		t.Fatalf("start %v, %d points ahead; want the target and the whole route", ac.RouteLine.Pos, len(ac.RouteLine.Ahead))
	}

	// Turned 6nm east of the route, too far for the start to go abeam it,
	// at 390 knots a minute is 6.5nm: past ONE and TWO and halfway on to
	// THREE.
	ac.Nav.FlightState.Position = math.Offset2LL(ac.Nav.FlightState.Position, 90, 6)
	ac.Nav.FlightState.GS = 390
	ac.updateRouteLineStart(1. / 60)
	want := math.Offset2LL(route[1], 180, 0.5)
	if d := math.NMDistance2LL(ac.RouteLine.Pos, want); d > 0.05 || len(ac.RouteLine.Ahead) != 3 {
		t.Errorf("start %.2fnm from halfway TWO to THREE with %d points ahead, want there with THREE FOUR KJFK ahead",
			d, len(ac.RouteLine.Ahead))
	}

	// The aircraft has not passed ONE, as it was vectored, but the line
	// starts past it.
	start, ahead := ac.routeLineRoute()
	if ac.Nav.Waypoints[0].Fix != "ONE" || start != ac.RouteLine.Pos || len(ahead) != 3 {
		t.Errorf("line starts at %v with %d points ahead, the aircraft next at %s", start, len(ahead),
			ac.Nav.Waypoints[0].Fix)
	}
}

// TestRouteLineStartAbeamTarget checks that the start of the route line
// goes abeam a target within 5nm of the route, whatever its ground speed,
// and stays on the route.
func TestRouteLineStartAbeamTarget(t *testing.T) {
	_, ac := makeFlightPlanDirectSim()
	route := routePoints(ac)
	ac.updateRouteLineStart(1. / 3600)

	// 4nm east of the route, halfway from TWO to THREE, and slow.
	abeam := math.Offset2LL(route[1], 180, 0.5)
	ac.Nav.FlightState.Position = math.Offset2LL(abeam, 90, 4)
	ac.Nav.FlightState.GS = 60
	// The start is on the leg to ONE, and looks only at that and the next
	// leg. The target is closest to the end of the next one, so the start
	// passes ONE and TWO in two updates and goes abeam it on the third.
	for range 3 {
		ac.updateRouteLineStart(1. / 3600)
	}
	if d := math.NMDistance2LL(ac.RouteLine.Pos, abeam); d > 0.05 {
		t.Errorf("start %.2fnm from abeam the target, want abeam it", d)
	}
}

// TestRouteLineStartAmended checks that a QU direct amendment starts the
// route line at the target again, as ERAM starts the amended route at the
// aircraft's present position.
func TestRouteLineStartAmended(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	ac.updateRouteLineStart(1. / 3600)
	ac.Nav.FlightState.Position = math.Offset2LL(ac.Nav.FlightState.Position, 90, 6)
	ac.Nav.FlightState.GS = 360
	ac.updateRouteLineStart(1. / 60)

	if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"THREE"}, false); err != nil {
		t.Fatal(err)
	}
	ac.updateRouteLineStart(1. / 3600)
	if ac.RouteLine.Pos != ac.Nav.FlightState.Position {
		t.Errorf("start %v after QU THREE, want the target %v", ac.RouteLine.Pos, ac.Nav.FlightState.Position)
	}
}
