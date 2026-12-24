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

// eramRoutePoints returns the locations of all of ERAM's route.
func eramRoutePoints(ac *Aircraft) []math.Point2LL {
	return util.MapSlice(ac.ERAMRoute.Waypoints, func(wp av.Waypoint) math.Point2LL { return wp.Location })
}

// restoreERAMRoute stores the aircraft's route as ERAM's again, from where it
// is, after a test has moved the route's points.
func restoreERAMRoute(ac *Aircraft) {
	ac.ERAMRoute = makeERAMRoute(ac.Nav.Waypoints, ac.Nav.FlightState.Position)
}

// ERAM's route leaves out points with no location and starts where the
// aircraft is.
func TestMakeERAMRoute(t *testing.T) {
	pos := math.Point2LL{-73, 39.9}
	r := makeERAMRoute([]av.Waypoint{
		{Fix: "ONE", Location: math.Point2LL{-73, 40}},
		{Fix: "NOWHERE"},
		{Fix: "KJFK", Location: math.Point2LL{-73, 40.3}},
	}, pos)
	if got := util.MapSlice(r.Ahead(), func(wp av.Waypoint) string { return wp.Fix }); !slices.Equal(got, []string{"ONE", "KJFK"}) {
		t.Errorf("route ahead is %v, want [ONE KJFK]", got)
	}
	if r.Start != pos || r.Pos != pos {
		t.Errorf("route starts at %v with the aircraft at %v on it, want both %v", r.Start, r.Pos, pos)
	}
}

// An aircraft's ERAM route is the route it has when it appears, from where it
// is.
func TestAddAircraftERAMRoute(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	delete(s.Aircraft, ac.ADSBCallsign)
	ac.ERAMRoute = ERAMRoute{}

	s.addAircraft(*ac)
	added := s.Aircraft[ac.ADSBCallsign]
	if got := eramRouteFixes(added); !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
		t.Errorf("ERAM's route is %v, want [ONE TWO THREE FOUR KJFK]", got)
	}
	if added.ERAMRoute.Pos != ac.Nav.FlightState.Position {
		t.Errorf("ERAM has the aircraft at %v, want where it is, %v", added.ERAMRoute.Pos, ac.Nav.FlightState.Position)
	}
}

// ERAM's route moves on as the aircraft flies it.
func TestERAMRouteFollowsAircraft(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	s.STARSComputer = makeSTARSComputer("TEST")
	s.State.Center = flightPlanDirectOrigin // not culled
	ac.Nav.Perf = db.DB.AircraftPerformance["A320"]
	ac.Nav.FlightState.IAS, ac.Nav.FlightState.GS = 250, 250
	// Until half a mile past ONE, halfway to TWO
	pastONE := math.Offset2LL(flightPlanDirectOrigin, 180, 0.5)
	for range 3 * 60 {
		s.State.SimTime = s.State.SimTime.Add(time.Second)
		s.updateState()
		if ac.Nav.FlightState.Position[1] < pastONE[1] {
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

// The test route runs south from 5nm south of the aircraft: ONE, then a
// mile on to each of TWO, THREE, FOUR and KJFK.

// A vectored aircraft's line start keeps to the route at filed TAS (radar ground
// speed if none is filed), passes fixes the aircraft doesn't, and stops at the
// route's end.
func TestERAMRouteFreeTrack(t *testing.T) {
	for _, tc := range []struct {
		name              string
		filedTAS, radarGS int
	}{
		{"filed", 390, 200},
		{"no filed speed", 0, 390},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ac := makeFlightPlanDirectSim()
			route := eramRoutePoints(ac)
			s.updateERAMRoute(ac, 1./3600)
			if ac.ERAMRoute.Pos != ac.Nav.FlightState.Position || len(ac.ERAMRoute.Ahead()) != len(route) {
				t.Fatalf("start %v, %d points ahead; want the target and the whole route", ac.ERAMRoute.Pos,
					len(ac.ERAMRoute.Ahead()))
			}

			// 6nm east of the route, too far for FLAT. 390 knots in calm air for a
			// minute is 6.5nm: past ONE and TWO, halfway to THREE.
			ac.FlightPlan.CruiseSpeed = tc.filedTAS
			ac.Nav.FlightState.Position = math.Offset2LL(ac.Nav.FlightState.Position, 90, 6)
			ac.Nav.FlightState.GS = float32(tc.radarGS)
			s.updateERAMRoute(ac, 1./60)
			want := math.Offset2LL(route[1], 180, 0.5)
			if d := math.NMDistance2LL(ac.ERAMRoute.Pos, want); d > 0.05 || len(ac.ERAMRoute.Ahead()) != 3 {
				t.Errorf("start %.2fnm from halfway TWO to THREE with %d points ahead, want there with THREE FOUR KJFK ahead",
					d, len(ac.ERAMRoute.Ahead()))
			}

			// The vectored aircraft hasn't passed ONE, but the line starts past it
			start, ahead := ac.ERAMRoute.linePoints()
			if ac.Nav.Waypoints[0].Fix != "ONE" || start != ac.ERAMRoute.Pos || len(ahead) != 3 {
				t.Errorf("line starts at %v with %d points ahead, the aircraft next at %s", start, len(ahead),
					ac.Nav.Waypoints[0].Fix)
			}

			// The pilot is sent direct FOUR without an amendment. ERAM doesn't
			// know, so the start stays where it is, on the route ERAM has.
			ac.Nav.Waypoints = ac.Nav.Waypoints[3:]
			pos := ac.ERAMRoute.Pos
			s.updateERAMRoute(ac, 0)
			if _, ahead := ac.ERAMRoute.linePoints(); ac.ERAMRoute.Pos != pos || !slices.Equal(ahead, route[2:]) {
				t.Errorf("start %v with %v ahead, want %v with %v ahead", ac.ERAMRoute.Pos, ahead, pos, route[2:])
			}

			// Two more minutes reach KJFK, the route's end, where it stays
			s.updateERAMRoute(ac, 2./60)
			s.updateERAMRoute(ac, 1./60)
			if start, ahead := ac.ERAMRoute.linePoints(); start != route[4] || len(ahead) != 1 || !ac.ERAMRoute.Free {
				t.Errorf("start %v with %d points ahead, free %v; want KJFK %v, free", start, len(ahead),
					ac.ERAMRoute.Free, route[4])
			}
		})
	}
}

// A FLAT track's line start goes abeam the target, whatever its speed.
func TestERAMRouteFlatTrack(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	route := eramRoutePoints(ac)
	s.updateERAMRoute(ac, 1./3600)

	// 4nm east of the route, halfway from TWO to THREE, slower than filed
	abeam := math.Offset2LL(route[1], 180, 0.5)
	ac.FlightPlan.CruiseSpeed = 390
	ac.Nav.FlightState.Position = math.Offset2LL(abeam, 90, 4)
	ac.Nav.FlightState.GS = 60
	// The start only looks at its leg and the next, so it takes two updates:
	// past ONE and TWO, then abeam the target.
	for range 2 {
		s.updateERAMRoute(ac, 1./3600)
	}
	if d := math.NMDistance2LL(ac.ERAMRoute.Pos, abeam); d > 0.05 || ac.ERAMRoute.Free {
		t.Errorf("start %.2fnm from abeam the target, free %v; want abeam it, FLAT", d, ac.ERAMRoute.Free)
	}
}

// A target rejoining its route ahead of a free track's line start is FLAT again,
// with the start abeam it.
func TestERAMRouteRejoin(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	// Points 20nm apart, so the target rejoins two legs ahead of the start
	one := ac.Nav.Waypoints[0].Location
	ac.Nav.Waypoints = ac.Nav.Waypoints[:4]
	for i := range ac.Nav.Waypoints {
		ac.Nav.Waypoints[i].Location = math.Offset2LL(one, 180, float32(20*i))
	}
	ac.FlightPlan.CruiseSpeed = 390
	ac.Nav.FlightState.Position = one
	restoreERAMRoute(ac)

	// Vectored 10nm off the route
	ac.Nav.FlightState.Position = math.Offset2LL(math.Offset2LL(one, 180, 10), 90, 10)
	s.updateERAMRoute(ac, 1./60)
	if !ac.ERAMRoute.Free {
		t.Fatalf("start %.1fnm from ONE, FLAT; want free", math.NMDistance2LL(ac.ERAMRoute.Pos, one))
	}

	// Back on the route between THREE and FOUR, 50nm from ONE
	ac.Nav.FlightState.Position = math.Offset2LL(one, 180, 50)
	s.updateERAMRoute(ac, 1./3600)
	if d := math.NMDistance2LL(ac.ERAMRoute.Pos, ac.Nav.FlightState.Position); d > 0.05 || ac.ERAMRoute.Free {
		t.Errorf("start %.1fnm from the target, free %v; want abeam it, FLAT", d, ac.ERAMRoute.Free)
	}
}

// A target rejoining behind a free track's line start, on the leg it went free on,
// is FLAT again with the start abeam it.
func TestERAMRouteRejoinBehind(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	// Points 10nm apart
	one := ac.Nav.Waypoints[0].Location
	ac.Nav.Waypoints = ac.Nav.Waypoints[:4]
	for i := range ac.Nav.Waypoints {
		ac.Nav.Waypoints[i].Location = math.Offset2LL(one, 180, float32(10*i))
	}
	ac.FlightPlan.CruiseSpeed = 390
	ac.Nav.FlightState.Position = one
	restoreERAMRoute(ac)

	// Vectored 10nm off for three minutes; the start goes 19.5nm, past TWO
	ac.Nav.FlightState.Position = math.Offset2LL(one, 90, 10)
	s.updateERAMRoute(ac, 3./60)

	// Back on the route 6nm past ONE, 4nm before TWO
	ac.Nav.FlightState.Position = math.Offset2LL(one, 180, 6)
	s.updateERAMRoute(ac, 1./3600)
	if d := math.NMDistance2LL(ac.ERAMRoute.Pos, ac.Nav.FlightState.Position); d > 0.05 || ac.ERAMRoute.Free {
		t.Errorf("start %.1fnm from the target, free %v; want abeam it, FLAT", d, ac.ERAMRoute.Free)
	}
}

// A target holding at a fix on its route, on and beside the leg into the fix, is
// FLAT with the start abeam it, though the start had gone past the fix.
func TestERAMRouteHold(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	// Points 20nm apart
	one := ac.Nav.Waypoints[0].Location
	ac.Nav.Waypoints = ac.Nav.Waypoints[:4]
	for i := range ac.Nav.Waypoints {
		ac.Nav.Waypoints[i].Location = math.Offset2LL(one, 180, float32(20*i))
	}
	two := ac.Nav.Waypoints[1].Location
	ac.Nav.FlightState.Position = one
	restoreERAMRoute(ac)

	// Along the route to just past TWO
	for _, nm := range []float32{10, 20.5} {
		ac.Nav.FlightState.Position = math.Offset2LL(one, 180, nm)
		s.updateERAMRoute(ac, 1./3600)
	}

	// Outbound 3nm east of the leg into TWO, then inbound on it
	for _, p := range [][2]float32{{6, 3}, {9, 3}, {7, 0}, {2, 0}} {
		abeam := math.Offset2LL(two, 0, p[0])
		ac.Nav.FlightState.Position = math.Offset2LL(abeam, 90, p[1])
		s.updateERAMRoute(ac, 1./3600)
		if d := math.NMDistance2LL(ac.ERAMRoute.Pos, abeam); d > 0.05 || ac.ERAMRoute.Free {
			t.Errorf("%vnm back from TWO, %vnm off: start %.1fnm from abeam, free %v; want abeam, FLAT",
				p[0], p[1], d, ac.ERAMRoute.Free)
		}
	}
}

// A pilot sent direct to a fix down the route without an amendment is FLAT
// until more than 5nm off the route ERAM has, then free, and the line stays on
// that route.
func TestERAMRouteUnamendedDirect(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	// The route goes 20nm east from ONE to TWO, 20nm south to THREE and 20nm
	// back west to FOUR, 20nm south of ONE.
	one := ac.Nav.Waypoints[0].Location
	ac.Nav.Waypoints = ac.Nav.Waypoints[:4]
	ac.Nav.Waypoints[1].Location = math.Offset2LL(one, 90, 20)
	ac.Nav.Waypoints[2].Location = math.Offset2LL(ac.Nav.Waypoints[1].Location, 180, 20)
	ac.Nav.Waypoints[3].Location = math.Offset2LL(one, 180, 20)
	ac.Nav.FlightState.Position = one
	restoreERAMRoute(ac)
	route := eramRoutePoints(ac)

	// Direct FOUR from ONE, cutting the corner. The line starts at ONE while
	// the track is FLAT, then moves on from it along the route.
	ac.Nav.Waypoints = ac.Nav.Waypoints[3:]
	for _, tc := range []struct {
		flownNM float32
		free    bool
		ahead   []math.Point2LL
	}{
		{4, false, route},    // 4nm off the route
		{7, true, route[1:]}, // 7nm off
	} {
		ac.Nav.FlightState.Position = math.Offset2LL(one, 180, tc.flownNM)
		s.updateERAMRoute(ac, 1./3600)
		if _, ahead := ac.ERAMRoute.linePoints(); ac.ERAMRoute.Free != tc.free || !slices.Equal(ahead, tc.ahead) {
			t.Errorf("%vnm toward FOUR: free %v with %v ahead, want free %v with %v ahead",
				tc.flownNM, ac.ERAMRoute.Free, ahead, tc.free, tc.ahead)
		}
	}
}

// QU direct restarts the line at the target and sends the scope the amended route
// from there.
func TestERAMRouteAmended(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	s.updateERAMRoute(ac, 1./3600)
	ac.Nav.FlightState.Position = math.Offset2LL(ac.Nav.FlightState.Position, 90, 6)
	ac.Nav.FlightState.GS = 360
	s.updateERAMRoute(ac, 1./60)

	sub := s.eventStream.Subscribe()
	defer sub.Unsubscribe()
	if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"THREE"}, false, false); err != nil {
		t.Fatal(err)
	}
	route := eramRoutePoints(ac)
	var line []math.Point2LL
	for _, e := range sub.Get() {
		if e.Type == FlightPlanDirectEvent {
			line = e.WaypointInfo
		}
	}
	if want := append([]math.Point2LL{ac.Nav.FlightState.Position}, route...); !slices.Equal(line, want) {
		t.Errorf("QU THREE drew %v, want from the target through %v", line, route)
	}

	s.updateERAMRoute(ac, 1./3600)
	if ac.ERAMRoute.Pos != ac.Nav.FlightState.Position {
		t.Errorf("start %v after QU THREE, want the target %v", ac.ERAMRoute.Pos, ac.Nav.FlightState.Position)
	}
}

// A FLAT track's route line starts at the radar ground speed and a free track's
// at the filed one.
func TestRouteLineGroundSpeed(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	ac.FlightPlan.CruiseSpeed = 240
	ac.Nav.FlightState.GS = 480
	s.updateERAMRoute(ac, 1./3600) // on the route, so FLAT
	if gs := s.routeLineGroundSpeed(ac)(ac.Nav.FlightState.Position, 180, 0); math.Abs(gs-480) > 0.5 {
		t.Errorf("FLAT track: the line starts at %v knots, want the radar 480", gs)
	}

	// With no route in its flight plan, a free track
	route := ac.FlightPlan.Route
	ac.FlightPlan.Route = ""
	if gs := s.routeLineGroundSpeed(ac)(ac.Nav.FlightState.Position, 180, 0); math.Abs(gs-240) > 0.5 {
		t.Errorf("no route: the line starts at %v knots, want the filed 240", gs)
	}
	ac.FlightPlan.Route = route

	// Turned 6nm off the route: a free track
	ac.Nav.FlightState.Position = math.Offset2LL(ac.Nav.FlightState.Position, 90, 6)
	s.updateERAMRoute(ac, 1./3600)
	if gs := s.routeLineGroundSpeed(ac)(ac.Nav.FlightState.Position, 180, 0); math.Abs(gs-240) > 0.5 {
		t.Errorf("free track: the line starts at %v knots, want the filed 240", gs)
	}
}

// Taking back a pilot's direct puts back ERAM's route as it was, with a free
// track's line start moved on along it for the time since.
func TestERAMRouteDirectRollbackFreeTrack(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	ac.FlightPlan.CruiseSpeed = 360 // 6nm a minute in calm air
	start := ac.ERAMRoute.Pos
	// 6nm east of the route, too far for FLAT
	ac.Nav.FlightState.Position = math.Offset2LL(ac.Nav.FlightState.Position, 90, 6)
	s.updateERAMRoute(ac, 0)

	res := s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, "DTHREE", 0, 0, "")
	s.ERAMRouteDirect(E2ETCW(), ac.ADSBCallsign, res.DirectFix)
	s.State.SimTime = s.State.SimTime.Add(30 * time.Second)
	s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, "ROLLBACK", 0, 0, "")

	if got := eramRouteFixes(ac); !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
		t.Errorf("ERAM's route is %v, want it back", got)
	}
	if d := math.NMDistance2LL(ac.ERAMRoute.Pos, math.Offset2LL(start, 180, 3)); d > 0.1 || !ac.ERAMRoute.Free {
		t.Errorf("line start %.2fnm from 3nm on along the route, free %v", d, ac.ERAMRoute.Free)
	}
}

// A track is free while its flight plan has no route or it is off its route,
// until a QU direct restarts the route at the target.
func TestFreeTrack(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	s.STARSComputer = makeSTARSComputer("TEST")
	freeTrack := func() bool { return makeDerivedState(s).Tracks[ac.ADSBCallsign].FreeTrack }
	s.updateERAMRoute(ac, 1./3600)
	if freeTrack() {
		t.Error("free on its route, want FLAT")
	}

	route := ac.FlightPlan.Route
	ac.FlightPlan.Route = ""
	if !freeTrack() {
		t.Error("FLAT with no route in its flight plan, want free")
	}
	ac.FlightPlan.Route = route

	ac.Nav.FlightState.Position = math.Offset2LL(ac.Nav.FlightState.Position, 90, 6)
	s.updateERAMRoute(ac, 1./3600)
	if !freeTrack() {
		t.Error("FLAT 6nm off its route, want free")
	}

	if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"THREE"}, false, false); err != nil {
		t.Fatal(err)
	}
	s.updateERAMRoute(ac, 1./3600)
	if freeTrack() {
		t.Error("free after QU THREE, want FLAT")
	}
}
