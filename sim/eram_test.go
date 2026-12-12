// sim/eram_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/util"
)

// flightPlanDirectOrigin is where ONE is in makeFlightPlanDirectSim: an FRD
// needs the magnetic variation where its fix is, which vice only has for
// North America.
var flightPlanDirectOrigin = math.Point2LL{-73.5, 40.5}

// makeFlightPlanDirectSim returns a sim with one associated aircraft on its
// own navigation along ONE TWO THREE FOUR to KJFK, which is also ERAM's route,
// 5nm north of ONE and on the frequency of the controller at E2ETCW, with its
// check-in still pending. ALPHA is a scenario fix off the route.
func makeFlightPlanDirectSim() (*Sim, *Aircraft) {
	o := flightPlanDirectOrigin
	s := NewTestSim(testLogger())
	s.State.NmPerLongitude = math.NMPerLongitudeAt(o)
	s.State.Fixes = map[string]math.Point2LL{"ALPHA": {o[0] + 0.1, o[1] + 0.2}}

	ac := MakeTestAircraft("AAL123", "22L")
	ac.Nav.Approach = nav.Approach{}
	ac.Nav.FlightState.Position = math.Point2LL{o[0], o[1] + 5.0/60}
	for i, fix := range []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"} {
		ac.Nav.Waypoints = append(ac.Nav.Waypoints, av.Waypoint{Fix: fix, Location: math.Point2LL{o[0], o[1] - float32(i)/60}})
	}
	ac.AssociateFlightPlan(&FlightPlan{ACID: "AAL123", ArrivalAirport: "KJFK", TrackingController: "125.0",
		OwningTCW: E2ETCW()})
	ac.ERAMRoute = makeERAMRoute(ac.Nav.Waypoints, ac.Nav.FlightState.Position)
	s.Aircraft[ac.ADSBCallsign] = ac

	s.PendingContacts["125.0"] = []PendingContact{{ADSBCallsign: ac.ADSBCallsign, TCP: "125.0",
		Type: PendingTransmissionArrival, ReadyTime: s.State.SimTime.Add(time.Minute)}}
	return s, ac
}

// routeFixes returns the fixes of the route the aircraft has been cleared on,
// which a direct-to it hasn't yet reacted to may have replaced.
func routeFixes(ac *Aircraft) []string {
	return util.MapSlice(ac.Nav.AssignedWaypoints(), func(wp av.Waypoint) string { return wp.Fix })
}

// eramRouteFixes returns the fixes of ERAM's route from where ERAM has the
// aircraft (ERAMRoute.Ahead).
func eramRouteFixes(ac *Aircraft) []string {
	return util.MapSlice(ac.ERAMRoute.Ahead(), func(wp av.Waypoint) string { return wp.Fix })
}

// presentPositionFRD returns the FRD FlightPlanDirect should start the flight
// plan's route with: the aircraft's position off ONE, 5nm away.
func presentPositionFRD(t *testing.T, ac *Aircraft) string {
	frd, ok := db.FormatFRD("ONE", flightPlanDirectOrigin, ac.Position())
	if !ok || !strings.HasSuffix(frd, "005") {
		t.Fatalf("FRD for the aircraft's position is %q", frd)
	}
	return frd
}

// TestSendRouteCoordinates checks the route lines QU draws. None of the
// route's points are fixes or navaids in the database, as with the latitude
// and longitude points and FRDs of filed routes.
func TestSendRouteCoordinates(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	ac.Nav.FlightState.GS = 225
	sub := s.eventStream.Subscribe()
	defer sub.Unsubscribe()
	qu := func(minutes int) Event {
		t.Helper()
		if err := s.SendRouteCoordinates(E2ETCW(), "AAL123", minutes); err != nil {
			t.Fatal(err)
		}
		events := sub.Get()
		i := slices.IndexFunc(events, func(e Event) bool { return e.Type == FixCoordinatesEvent })
		if i == -1 {
			t.Fatalf("QU %d posted no route coordinates", minutes)
		}
		// Only the scope of the position that entered QU draws the line.
		if to, want := events[i].ToController, s.State.PrimaryPositionForTCW(E2ETCW()); to != want {
			t.Errorf("QU %d's line is for %q, want %q", minutes, to, want)
		}
		return events[i]
	}

	// No update yet, so the line starts at the target
	start := ac.Nav.FlightState.Position
	route := util.MapSlice(ac.Nav.Waypoints, func(wp av.Waypoint) math.Point2LL { return wp.Location })
	whole := append([]math.Point2LL{start}, route...)
	if e := qu(-1); !slices.Equal(e.WaypointInfo, whole) || e.RouteTruncated {
		t.Errorf("QU /M drew %v, truncated %v, want the target and the whole route %v", e.WaypointInfo,
			e.RouteTruncated, route)
	}

	// No filed TAS, so radar ground speed.
	// Two minutes at 225 knots is 7.5nm, 5nm to ONE, a mile on to each of
	// TWO and THREE and half a mile toward FOUR. The line is cut short of
	// the route's end, so the scope draws no X.
	want := math.Offset2LL(route[2], 180, 0.5)
	e := qu(2)
	if got := e.WaypointInfo; len(got) != 5 || got[0] != start || !slices.Equal(got[1:4], route[:3]) ||
		math.NMDistance2LL(got[4], want) > 0.05 || !e.RouteTruncated {
		t.Errorf("QU 2 drew %v, truncated %v, want ONE TWO THREE and the end at %v, truncated", got, e.RouteTruncated, want)
	}

	// Three minutes is 11.25nm, past the end of the 9nm route
	if e := qu(3); !slices.Equal(e.WaypointInfo, whole) || e.RouteTruncated {
		t.Errorf("QU 3 drew %v, truncated %v, want the whole route %v", e.WaypointInfo, e.RouteTruncated, route)
	}

	// Calm air. Radar 480 fading to filed 240 averages 440 knots over the
	// first minute: 7.33nm, a third of a mile past THREE.
	ac.FlightPlan.CruiseSpeed = 240
	ac.Nav.FlightState.GS = 480
	want = math.Offset2LL(route[2], 180, 1./3)
	if got := qu(1).WaypointInfo; len(got) != 5 || math.NMDistance2LL(got[4], want) > 0.05 {
		t.Errorf("QU 1 from a radar 480 knots drew %v, want the end at %v", got, want)
	}

	// Radar 60 fading to filed 120: 4.5nm in the fade, then 2nm, half a mile past TWO
	ac.FlightPlan.CruiseSpeed = 120
	ac.Nav.FlightState.GS = 60
	want = math.Offset2LL(route[1], 180, 0.5)
	if got := qu(4).WaypointInfo; len(got) != 4 || math.NMDistance2LL(got[3], want) > 0.05 {
		t.Errorf("QU 4 from a radar 60 knots drew %v, want the end at %v", got, want)
	}

	// ERAM isn't told of a direct by voice, so its route is still drawn
	ac.Nav.Waypoints = ac.Nav.Waypoints[3:] // the pilot flying direct FOUR
	if e := qu(-1); !slices.Equal(e.WaypointInfo, whole) {
		t.Errorf("QU /M after a direct by voice drew %v, want ERAM's route %v", e.WaypointInfo, whole)
	}
}

// TestFlightPlanDirect checks that QU ALPHA THREE amends ERAM's route to ALPHA
// THREE FOUR KJFK, with the flight plan's route starting at an FRD off ONE and
// leaving off the destination, as flight plan routes do, and,
// when the controller asks for it, clears the pilot on it: the pilot reads
// it back and doesn't check in again afterward. Otherwise the pilot flies on
// as before.
func TestFlightPlanDirect(t *testing.T) {
	for _, issueDirect := range []bool{false, true} {
		s, ac := makeFlightPlanDirectSim()
		frd := presentPositionFRD(t, ac)
		sub := s.eventStream.Subscribe()

		callsign, readback, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"ALPHA", "THREE"}, issueDirect, false)
		events := sub.Get()
		sub.Unsubscribe()
		if err != nil {
			t.Fatalf("issueDirect %v: %v", issueDirect, err)
		}

		if got := eramRouteFixes(ac); !slices.Equal(got, []string{"ALPHA", "THREE", "FOUR", "KJFK"}) {
			t.Errorf("issueDirect %v: ERAM's route is %v, want [ALPHA THREE FOUR KJFK]", issueDirect, got)
		}
		pilotRoute := []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}
		if issueDirect {
			pilotRoute = []string{"ALPHA", "THREE", "FOUR", "KJFK"}
		}
		if got := routeFixes(ac); !slices.Equal(got, pilotRoute) {
			t.Errorf("issueDirect %v: pilot's route is %v, want %v", issueDirect, got, pilotRoute)
		}
		if route, want := ac.FlightPlan.Route, "/. "+frd+" ALPHA THREE FOUR"; route != want {
			t.Errorf("issueDirect %v: flight plan route is %q, want %q", issueDirect, route, want)
		}
		spoke := slices.ContainsFunc(events, func(e Event) bool {
			return e.Type == RadioTransmissionEvent && e.ADSBCallsign == "AAL123"
		})
		if spoke != issueDirect || (readback != "") != issueDirect {
			t.Errorf("issueDirect %v: readback %q, transmission posted %v", issueDirect, readback, spoke)
		}
		if issueDirect && callsign != "AAL123" {
			t.Errorf("readback is attributed to %q", callsign)
		}
		if pending := s.hasPendingCheckIn(ac.ADSBCallsign); pending == issueDirect {
			t.Errorf("issueDirect %v: check-in still pending %v", issueDirect, pending)
		}
		// Only the scope of the position that entered QU draws the route.
		if i := slices.IndexFunc(events, func(e Event) bool { return e.Type == FlightPlanDirectEvent }); i == -1 {
			t.Errorf("issueDirect %v: the amended route wasn't drawn", issueDirect)
		} else if to, want := events[i].ToController, s.State.PrimaryPositionForTCW(E2ETCW()); to != want {
			t.Errorf("issueDirect %v: the amended route is drawn for %q, want %q", issueDirect, to, want)
		}
	}
}

// TestFlightPlanDirectNeedsTrackControl checks that a controller without
// control of the track can't amend its route, and that one who has it but
// isn't talking to the pilot amends ERAM's route without a radio call,
// leaving the pilot's alone.
func TestFlightPlanDirectNeedsTrackControl(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	delete(s.PrivilegedTCWs, E2ETCW())
	ac.FlightPlan.TrackingController, ac.FlightPlan.OwningTCW = "126.0", "OTHER"

	if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"THREE"}, true, false); err != av.ErrOtherControllerHasTrack {
		t.Errorf("amending another controller's track: got %v, want ErrOtherControllerHasTrack", err)
	}
	if got := eramRouteFixes(ac); !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
		t.Errorf("refused amendment changed ERAM's route to %v", got)
	}

	ac.FlightPlan.TrackingController, ac.FlightPlan.OwningTCW = "125.0", E2ETCW()
	ac.ControllerFrequency = "126.0"
	_, readback, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"THREE"}, true, false)
	if err != nil {
		t.Fatalf("amending own track: %v", err)
	}
	if got := eramRouteFixes(ac); !slices.Equal(got, []string{"THREE", "FOUR", "KJFK"}) {
		t.Errorf("ERAM's route is %v, want [THREE FOUR KJFK]", got)
	}
	if got := routeFixes(ac); !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
		t.Errorf("pilot on another frequency was rerouted to %v", got)
	}
	if readback != "" {
		t.Errorf("pilot on another frequency read back %q", readback)
	}
}

// With /OK a controller amends the route of a flight another sector of the
// facility controls, without a word to its pilot. A flight a neighboring
// facility controls is still refused.
func TestFlightPlanDirectOverride(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	delete(s.PrivilegedTCWs, E2ETCW())
	s.State.Controllers = map[ControlPosition]*av.Controller{
		"126.0": {Position: "126.0"},
		"N4P":   {Position: "4P", FacilityIdentifier: "N"},
	}

	ac.FlightPlan.TrackingController, ac.FlightPlan.OwningTCW = "N4P", "OTHER"
	if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"THREE"}, true, true); err != av.ErrOtherControllerHasTrack {
		t.Errorf("/OK on a neighboring facility's track: got %v, want ErrOtherControllerHasTrack", err)
	}
	if got := eramRouteFixes(ac); !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
		t.Errorf("refused amendment changed ERAM's route to %v", got)
	}

	ac.FlightPlan.TrackingController, ac.ControllerFrequency = "126.0", "126.0"
	_, readback, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"THREE"}, true, true)
	if err != nil {
		t.Fatalf("/OK on another sector's track: %v", err)
	}
	if got := eramRouteFixes(ac); !slices.Equal(got, []string{"THREE", "FOUR", "KJFK"}) {
		t.Errorf("ERAM's route is %v, want [THREE FOUR KJFK]", got)
	}
	if got := routeFixes(ac); !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
		t.Errorf("the other sector's pilot was rerouted to %v", got)
	}
	if readback != "" {
		t.Errorf("the other sector's pilot read back %q", readback)
	}
}

// TestFlightPlanDirectToLocation checks that QU can take the aircraft through
// a location given as an FRD off a scenario fix, which ends up in the flight
// plan's route as entered.
func TestFlightPlanDirectToLocation(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	frd := presentPositionFRD(t, ac)

	if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"ALPHA090030", "FOUR"}, false, false); err != nil {
		t.Fatal(err)
	}
	if wp := ac.ERAMRoute.Waypoints[0]; wp.Fix != "ALPHA090030" {
		t.Errorf("first waypoint is %s, want ALPHA090030", wp.Fix)
	} else if d := math.NMDistance2LL(wp.Location, s.State.Fixes["ALPHA"]); math.Abs(d-30) > 0.3 {
		t.Errorf("ALPHA090030 is %.1fnm from ALPHA", d)
	}
	if route, want := ac.FlightPlan.Route, "/. "+frd+" ALPHA090030 FOUR"; route != want {
		t.Errorf("flight plan route is %q, want %q", route, want)
	}
}

// TestFlightPlanDirectAmendsPendingRoute checks that QU amends the route of a
// direct-to the pilot hasn't reacted to yet, which is what the aircraft will
// fly: the pilot can then be cleared direct to the amendment's first fix, and
// the amendment isn't lost when the earlier clearance takes effect.
func TestFlightPlanDirectAmendsPendingRoute(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	if _, err := s.DirectFix(E2ETCW(), ac.ADSBCallsign, "TWO", av.TurnClosest, 0); err != nil {
		t.Fatal(err)
	}

	_, readback, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"ALPHA", "THREE"}, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := routeFixes(ac); !slices.Equal(got, []string{"ALPHA", "THREE", "FOUR", "KJFK"}) {
		t.Errorf("cleared route is %v, want [ALPHA THREE FOUR KJFK]", got)
	}
	if strings.Contains(readback, "unable") {
		t.Errorf("pilot read back %q", readback)
	}
}

// A QU reroute that doesn't tie into ERAM's route draws the route ERAM has and
// changes nothing.
func TestFlightPlanDirectRejectShowsRoute(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	sub := s.eventStream.Subscribe()
	defer sub.Unsubscribe()
	start, ahead := ac.ERAMRoute.linePoints()
	route := append([]math.Point2LL{start}, ahead...)

	if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"ALPHA"}, true, false); err != av.ErrNoMatchingFix {
		t.Fatalf("QU ALPHA: got %v, want ErrNoMatchingFix", err)
	}
	events := sub.Get()
	if i := slices.IndexFunc(events, func(e Event) bool { return e.Type == FixCoordinatesEvent }); i == -1 {
		t.Error("rejected QU drew nothing")
	} else if !slices.Equal(events[i].WaypointInfo, route) {
		t.Errorf("rejected QU drew %v, want ERAM's route %v", events[i].WaypointInfo, route)
	}
	if slices.ContainsFunc(events, func(e Event) bool {
		return e.Type == FlightPlanDirectEvent || e.Type == RadioTransmissionEvent
	}) {
		t.Error("rejected QU amended the route or called the pilot")
	}
	for _, got := range [][]string{eramRouteFixes(ac), routeFixes(ac)} {
		if !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
			t.Errorf("rejected QU changed a route to %v", got)
		}
	}
}

// A QU reroute's last point given by its location, as a trackball pick is,
// ties into ERAM's route at the end of the leg ahead it is near, and is
// rejected if it isn't near one. The pilot is cleared direct to the amended
// route's first point.
func TestFlightPlanDirectPick(t *testing.T) {
	// The aircraft on the route's line at latitude lat, with THREE next on
	// ERAM's route: on the leg from TWO, or, after QU THREE if qu is set, on
	// one from the aircraft.
	atLatitude := func(lat float32, qu bool) func(ac *Aircraft) {
		return func(ac *Aircraft) {
			ac.Nav.FlightState.Position = math.Point2LL{-73.5, lat}
			if qu {
				ac.ERAMRoute = makeERAMRoute(ac.Nav.Waypoints[2:], ac.Nav.FlightState.Position)
			} else {
				ac.ERAMRoute.Next = 2
			}
		}
	}
	// As atLatitude(3953N), with the route turning at THREE: FOUR is 20nm
	// from it on 080
	turnAtThree := func(ac *Aircraft) {
		ac.Nav.Waypoints[3].Location = math.Offset2LL(ac.Nav.Waypoints[2].Location, 80, 20)
		ac.ERAMRoute = makeERAMRoute(ac.Nav.Waypoints, ac.Nav.FlightState.Position)
		atLatitude(39+53./60, false)(ac)
	}
	// A point of the scenario's own, 6nm before THREE
	internalPoint := func(ac *Aircraft) {
		wp := av.Waypoint{Fix: "_HO", Location: math.Point2LL{-73.5, 39 + 56./60}}
		ac.Nav.Waypoints = slices.Insert(ac.Nav.Waypoints, 2, wp)
		ac.ERAMRoute = makeERAMRoute(ac.Nav.Waypoints, ac.Nav.FlightState.Position)
	}
	for _, tc := range []struct {
		fixes []string
		setup func(ac *Aircraft)
		want  []string // nil if rejected
	}{
		// 1.5nm east of the leg from TWO to THREE
		{fixes: []string{"4000N/07328W"}, want: []string{"4000N/07328W", "THREE", "FOUR"}},
		{fixes: []string{"ALPHA", "4000N/07328W"}, want: []string{"ALPHA", "4000N/07328W", "THREE", "FOUR"}},
		// 3nm and 7.7nm east of it
		{fixes: []string{"4000N/07326W"}},
		{fixes: []string{"4000N/07320W"}},
		// At THREE and about a mile from it
		{fixes: []string{"3950N/07330W"}, want: []string{"THREE", "FOUR"}},
		{fixes: []string{"3951N/07331W"}, want: []string{"THREE", "FOUR"}},
		// A fix 1.5nm east of the leg, which isn't on the route
		{fixes: []string{"BRAVO"}},
		// 1.5nm east of the leg, 2nm behind the aircraft and 4nm ahead of it
		{fixes: []string{"4002N/07328W"}, setup: atLatitude(40, false)},
		{fixes: []string{"3956N/07328W"}, setup: atLatitude(40, false), want: []string{"3956N/07328W", "THREE", "FOUR"}},
		{fixes: []string{"4002N/07328W"}, setup: atLatitude(40, true)},
		{fixes: []string{"3956N/07328W"}, setup: atLatitude(40, true), want: []string{"3956N/07328W", "THREE", "FOUR"}},
		// 1nm behind the aircraft 3nm before THREE, and 4nm from THREE
		{fixes: []string{"3954N/07329W"}, setup: atLatitude(39+53./60, false)},
		{fixes: []string{"3954N/07329W"}, setup: atLatitude(39+53./60, true)},
		// 7nm ahead of the aircraft 3nm past THREE on a heading, 1.5nm east of
		// THREE-FOUR
		{fixes: []string{"3940N/07328W"}, setup: atLatitude(39+47./60, true), want: []string{"3940N/07328W", "FOUR"}},
		// 15nm east of the aircraft and 1nm north of it, 1.3nm north of
		// THREE-FOUR
		{fixes: []string{"3954N/07310W"}, setup: turnAtThree, want: []string{"3954N/07310W", "FOUR"}},
		// 1.3nm from the scenario's point and 0.8nm east of the leg after it
		{fixes: []string{"3955N/07329W"}, setup: internalPoint, want: []string{"3955N/07329W", "THREE", "FOUR"}},
	} {
		s, ac := makeFlightPlanDirectSim()
		s.State.Fixes["BRAVO"] = math.Point2LL{-73.4674, 40}
		// ONE, then 20nm on to each of TWO, THREE and FOUR
		o := flightPlanDirectOrigin
		ac.Nav.Waypoints = ac.Nav.Waypoints[:4]
		for i := range ac.Nav.Waypoints {
			ac.Nav.Waypoints[i].Location = math.Point2LL{o[0], o[1] - float32(i)/3}
		}
		ac.ERAMRoute = makeERAMRoute(ac.Nav.Waypoints, ac.Nav.FlightState.Position)
		if tc.setup != nil {
			tc.setup(ac)
		}

		_, readback, err := s.FlightPlanDirect(E2ETCW(), "AAL123", tc.fixes, true, false)
		if tc.want == nil {
			if err != av.ErrNoMatchingFix {
				t.Errorf("QU %v: error %v, want %v", tc.fixes, err, av.ErrNoMatchingFix)
			}
			continue
		}
		if err != nil {
			t.Errorf("QU %v: %v", tc.fixes, err)
			continue
		}
		if got := eramRouteFixes(ac); !slices.Equal(got, tc.want) {
			t.Errorf("QU %v: ERAM's route is %v, want %v", tc.fixes, got, tc.want)
		}
		if got := routeFixes(ac); !slices.Equal(got, tc.want) {
			t.Errorf("QU %v: the pilot's route is %v, want %v", tc.fixes, got, tc.want)
		}
		if !strings.Contains(strings.ToLower(readback), "direct "+strings.ToLower(tc.want[0])) {
			t.Errorf("QU %v: the pilot read back %q, want direct %s", tc.fixes, readback, tc.want[0])
		}
		if want := strings.Join(tc.want, " "); !strings.HasSuffix(ac.FlightPlan.Route, want) {
			t.Errorf("QU %v: the flight plan's route is %q, want it to end %q", tc.fixes, ac.FlightPlan.Route, want)
		}
	}
}

// QU ties into ERAM's route, not the pilot's: after a direct to FOUR by voice,
// QU ALPHA THREE still ties in at THREE, and a pilot cleared on it rejoins
// ERAM's route. A fix the aircraft has passed, or one not on the route,
// doesn't tie in.
func TestFlightPlanDirectERAMRoute(t *testing.T) {
	for _, issueDirect := range []bool{false, true} {
		s, ac := makeFlightPlanDirectSim()
		if _, err := s.DirectFix(E2ETCW(), ac.ADSBCallsign, "FOUR", av.TurnClosest, 0); err != nil {
			t.Fatal(err)
		}
		if got := eramRouteFixes(ac); !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
			t.Fatalf("a direct by voice changed ERAM's route to %v", got)
		}

		// Half a mile past ONE
		ac.Nav.FlightState.Position = math.Offset2LL(flightPlanDirectOrigin, 180, 0.5)
		s.updateERAMRoute(ac, 1./3600)
		for _, fix := range []string{"ONE", "ALPHA"} {
			if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{fix}, issueDirect, false); err != av.ErrNoMatchingFix {
				t.Errorf("issueDirect %v: QU %s: got %v, want ErrNoMatchingFix", issueDirect, fix, err)
			}
		}
		if got := eramRouteFixes(ac); !slices.Equal(got, []string{"TWO", "THREE", "FOUR", "KJFK"}) {
			t.Errorf("issueDirect %v: rejected amendments changed ERAM's route to %v", issueDirect, got)
		}

		if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"ALPHA", "THREE"}, issueDirect, false); err != nil {
			t.Fatalf("issueDirect %v: %v", issueDirect, err)
		}
		if got := eramRouteFixes(ac); !slices.Equal(got, []string{"ALPHA", "THREE", "FOUR", "KJFK"}) {
			t.Errorf("issueDirect %v: ERAM's route is %v, want [ALPHA THREE FOUR KJFK]", issueDirect, got)
		}
		pilotRoute := []string{"FOUR", "KJFK"}
		if issueDirect {
			pilotRoute = []string{"ALPHA", "THREE", "FOUR", "KJFK"}
		}
		if got := routeFixes(ac); !slices.Equal(got, pilotRoute) {
			t.Errorf("issueDirect %v: pilot's route is %v, want %v", issueDirect, got, pilotRoute)
		}
	}
}

// A direct the pilot took amends ERAM's route as QU does, without drawing it,
// if it's to a fix on the route and the controller has the track.
func TestERAMRouteDirect(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	frd := presentPositionFRD(t, ac)
	sub := s.eventStream.Subscribe()
	defer sub.Unsubscribe()
	unchanged := func(step string) {
		t.Helper()
		if got := eramRouteFixes(ac); !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
			t.Errorf("%s changed ERAM's route to %v", step, got)
		}
	}

	s.ERAMRouteDirect(E2ETCW(), ac.ADSBCallsign, "ALPHA")
	unchanged("a direct off the route")

	delete(s.PrivilegedTCWs, E2ETCW())
	ac.FlightPlan.TrackingController, ac.FlightPlan.OwningTCW = "126.0", "OTHER"
	s.ERAMRouteDirect(E2ETCW(), ac.ADSBCallsign, "THREE")
	unchanged("a direct from a controller without the track")

	// Not yet theirs while the handoff to them is still pending
	ac.FlightPlan.HandoffController = "125.0"
	s.ERAMRouteDirect(E2ETCW(), ac.ADSBCallsign, "THREE")
	unchanged("a direct from the controller a handoff is pending to")
	ac.FlightPlan.HandoffController = ""

	ac.FlightPlan.TrackingController, ac.FlightPlan.OwningTCW = "125.0", E2ETCW()
	s.ERAMRouteDirect(E2ETCW(), ac.ADSBCallsign, "THREE")
	if got := eramRouteFixes(ac); !slices.Equal(got, []string{"THREE", "FOUR", "KJFK"}) {
		t.Errorf("ERAM's route is %v, want [THREE FOUR KJFK]", got)
	}
	if route, want := ac.FlightPlan.Route, "/. "+frd+" THREE FOUR"; route != want {
		t.Errorf("flight plan route is %q, want %q", route, want)
	}
	if slices.ContainsFunc(sub.Get(), func(e Event) bool {
		return e.Type == FlightPlanDirectEvent || e.Type == FixCoordinatesEvent
	}) {
		t.Error("the amended route was drawn")
	}
}

// A transmission's result names the fix of a direct the pilot took, and only
// then.
func TestRunControlCommandsDirectFix(t *testing.T) {
	for _, tc := range []struct {
		cmds, want   string
		holding      bool
		descendingTo float32
	}{
		{cmds: "DTHREE", want: "THREE"},
		{cmds: "H090 DFOUR", want: "FOUR"},
		{cmds: "H090/DFOUR", want: "FOUR"},
		{cmds: "RC20/DFOUR", want: "FOUR", descendingTo: 2000},
		{cmds: "DFOUR", want: "FOUR", holding: true},
		{cmds: "DZZZZ"}, // unable
		{cmds: "H090"},
		{cmds: "RC20/H090", descendingTo: 2000},
	} {
		s, ac := makeFlightPlanDirectSim()
		if tc.holding {
			ac.Nav.Heading = nav.Heading{Hold: &nav.FlyHold{
				Hold:        av.Hold{Fix: "ONE", InboundCourse: 180, TurnDirection: av.TurnRight, LegMinutes: 1},
				FixLocation: ac.Nav.Waypoints[0].Location,
			}}
			ac.Nav.FixAssignments = make(map[string]nav.FixAssignment)
		}
		if tc.descendingTo != 0 {
			ac.Nav.Altitude.Assigned = &tc.descendingTo
		}
		if got := s.RunAircraftControlCommands(E2ETCW(), "AAL123", tc.cmds, 0, 0, "").DirectFix; got != tc.want {
			t.Errorf("%s: direct fix %q, want %q", tc.cmds, got, tc.want)
		}
	}
}

// A direct to several fixes the pilot took amends ERAM's route as QU with
// the same fixes does: through the first ones and on from the last, which is
// on the route. Out of a hold too.
func TestERAMRouteDirectSeveralFixes(t *testing.T) {
	for _, tc := range []struct {
		name, cmds string
		holding    bool
		qu, want   []string
	}{
		{name: "on the route", cmds: "DTWO..THREE", qu: []string{"TWO", "THREE"},
			want: []string{"TWO", "THREE", "FOUR", "KJFK"}},
		{name: "off the route", cmds: "DDPK..THREE", qu: []string{"DPK", "THREE"},
			want: []string{"DPK", "THREE", "FOUR", "KJFK"}},
		{name: "out of a hold", cmds: "DDPK..THREE", holding: true, qu: []string{"DPK", "THREE"},
			want: []string{"DPK", "THREE", "FOUR", "KJFK"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ac := makeFlightPlanDirectSim()
			if tc.holding {
				ac.Nav.Heading = nav.Heading{Hold: &nav.FlyHold{
					Hold:        av.Hold{Fix: "ONE", InboundCourse: 180, TurnDirection: av.TurnRight, LegMinutes: 1},
					FixLocation: ac.Nav.Waypoints[0].Location,
				}}
				ac.Nav.FixAssignments = make(map[string]nav.FixAssignment)
			}
			fpRoute := ac.FlightPlan.Route
			res := s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, tc.cmds, 0, 0, "")
			s.ERAMRouteDirect(E2ETCW(), ac.ADSBCallsign, append(res.DirectVia, res.DirectFix)...)
			if got := eramRouteFixes(ac); !slices.Equal(got, tc.want) {
				t.Errorf("ERAM's route is %v, want %v", got, tc.want)
			}

			// QU looks its fixes up, and the route's aren't in the database.
			qs, qac := makeFlightPlanDirectSim()
			for _, wp := range qac.Nav.Waypoints {
				qs.State.Fixes[wp.Fix] = wp.Location
			}
			if _, _, err := qs.FlightPlanDirect(E2ETCW(), "AAL123", tc.qu, false, false); err != nil {
				t.Fatal(err)
			}
			if got, want := eramRouteFixes(ac), eramRouteFixes(qac); !slices.Equal(got, want) {
				t.Errorf("ERAM's route is %v, QU %v gives %v", got, tc.qu, want)
			}
			if got, want := ac.FlightPlan.Route, qac.FlightPlan.Route; got != want {
				t.Errorf("flight plan route is %q, QU %v gives %q", got, tc.qu, want)
			}

			s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, "ROLLBACK", 0, 0, "")
			if got := eramRouteFixes(ac); !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
				t.Errorf("ERAM's route is %v after the rollback", got)
			}
			if ac.FlightPlan.Route != fpRoute {
				t.Errorf("flight plan route is %q after the rollback, want %q", ac.FlightPlan.Route, fpRoute)
			}
		})
	}
}

// Undoing a transmission undoes the amendment its direct made to ERAM's
// route, unless the route was amended again since.
func TestERAMRouteDirectRollback(t *testing.T) {
	for _, tc := range []struct {
		name, undo string
		quAfter    bool
		want       []string
	}{
		{name: "rollback", undo: "ROLLBACK", want: []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}},
		{name: "correction to another aircraft", undo: "CORRECTION",
			want: []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}},
		{name: "QU since", undo: "ROLLBACK", quAfter: true, want: []string{"FOUR", "KJFK"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ac := makeFlightPlanDirectSim()
			fpRoute := ac.FlightPlan.Route
			other := MakeTestAircraft("UAL456", "22L")
			other.ControllerFrequency = ac.ControllerFrequency
			s.Aircraft[other.ADSBCallsign] = other

			res := s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, "DTHREE", 0, 0, "")
			s.ERAMRouteDirect(E2ETCW(), ac.ADSBCallsign, res.DirectFix)
			if got := eramRouteFixes(ac); !slices.Equal(got, []string{"THREE", "FOUR", "KJFK"}) {
				t.Fatalf("ERAM's route is %v after DTHREE", got)
			}
			if tc.quAfter {
				if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"FOUR"}, false, false); err != nil {
					t.Fatal(err)
				}
			}

			if tc.undo == "ROLLBACK" {
				s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, "ROLLBACK", 0, 0, "")
			} else {
				s.RunAircraftControlCommands(E2ETCW(), other.ADSBCallsign, "CORRECTION H090", 0, 0, "")
			}
			if got := eramRouteFixes(ac); !slices.Equal(got, tc.want) {
				t.Errorf("ERAM's route is %v, want %v", got, tc.want)
			}
			if !tc.quAfter && ac.FlightPlan.Route != fpRoute {
				t.Errorf("flight plan route is %q, want %q", ac.FlightPlan.Route, fpRoute)
			}
		})
	}
}

// An arrival reroute the pilot took amends ERAM's route to the new one, direct
// to the fix and along the STAR to the destination, if the controller has the
// track. The flight plan's route names the STAR. A direct after the reroute
// in the same transmission is along the new route, and one before it is moot.
// Undoing the transmission puts back ERAM's old route.
func TestERAMReroute(t *testing.T) {
	tpgun := []string{"WLFMN", "MAVVV", "TPGUN", "HLIWD"}
	for _, tc := range []struct {
		name, cmds     string
		otherTrack     bool
		directFix, fix string
		want           []string // how ERAM's route starts
		fpEnd          string   // how the flight plan's route ends
	}{
		{name: "reroute", cmds: "DSAYCH.FERRL2", fix: "SAYCH", want: []string{"SAYCH", "NUTTZ", "WNGNT", "FERRL"},
			fpEnd: " SAYCH FERRL2"},
		{name: "direct after", cmds: "DSAYCH.FERRL2 DFERRL", directFix: "FERRL", fix: "SAYCH",
			want: []string{"FERRL", "GMOTR"}, fpEnd: " FERRL GMOTR CHEWZ COBBO"},
		{name: "direct before", cmds: "DMAVVV DSAYCH.FERRL2", fix: "SAYCH",
			want: []string{"SAYCH", "NUTTZ", "WNGNT", "FERRL"}, fpEnd: " SAYCH FERRL2"},
		{name: "another controller's track", cmds: "DSAYCH.FERRL2", otherTrack: true, fix: "SAYCH", want: tpgun},
		{name: "unable", cmds: "DSAYCH.TPGUN2", want: tpgun},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ac := makeRerouteSim(t)
			fpRoute := ac.FlightPlan.Route
			res := s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, tc.cmds, 0, 0, "")
			if res.Error != nil {
				t.Fatal(res.Error)
			}
			if res.DirectFix != tc.directFix || res.RerouteFix != tc.fix || (tc.fix != "") != (res.RerouteSTAR == "FERRL2") {
				t.Fatalf("direct %q, reroute %q %q; want direct %q, reroute %q FERRL2", res.DirectFix,
					res.RerouteFix, res.RerouteSTAR, tc.directFix, tc.fix)
			}
			if tc.otherTrack {
				delete(s.PrivilegedTCWs, E2ETCW())
				ac.FlightPlan.TrackingController, ac.FlightPlan.OwningTCW = "126.0", "OTHER"
			}
			// As the dispatcher does
			if res.RerouteSTAR != "" {
				s.ERAMReroute(E2ETCW(), ac.ADSBCallsign, res.RerouteFix, res.RerouteSTAR)
			}
			if res.DirectFix != "" {
				s.ERAMRouteDirect(E2ETCW(), ac.ADSBCallsign, res.DirectFix)
			}

			got := eramRouteFixes(ac)
			if len(got) < len(tc.want) || !slices.Equal(got[:len(tc.want)], tc.want) || got[len(got)-1] != "KDTW" {
				t.Errorf("ERAM's route is %v, want it to start %v and end at KDTW", got, tc.want)
			}
			if fp := ac.FlightPlan.Route; tc.want[0] == tpgun[0] && fp != fpRoute {
				t.Errorf("flight plan route is %q, want it unchanged", fp)
			} else if tc.want[0] != tpgun[0] && (!strings.HasPrefix(fp, "/. ") || !strings.HasSuffix(fp, tc.fpEnd)) {
				t.Errorf("flight plan route is %q, want it from the present position, ending %q", fp, tc.fpEnd)
			}

			if tc.otherTrack {
				return
			}
			s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, "ROLLBACK", 0, 0, "")
			if got := eramRouteFixes(ac); len(got) < 4 || !slices.Equal(got[:4], tpgun) {
				t.Errorf("after rollback ERAM's route is %v, want it to start %v", got, tpgun)
			}
			if ac.FlightPlan.Route != fpRoute {
				t.Errorf("after rollback flight plan route is %q, want %q", ac.FlightPlan.Route, fpRoute)
			}
		})
	}
}

// TestLocalArrival checks which flights STARS turns from departures into
// arrivals when they are acquired: those whose exit fix is an airport the
// sim lands IFR flights at and that the departure airport's TRACON works.
func TestLocalArrival(t *testing.T) {
	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		TRACONs: map[string]db.TRACON{"T75": {}},
		Airports: map[av.ICAOAirportCode]db.Airport{
			"KDEP": {Id: "KDEP", LocalCode: "DEP", TRACON: "T75"},
			"KLCL": {Id: "KLCL", LocalCode: "LCL", TRACON: "T75"},
			"KNOA": {Id: "KNOA", LocalCode: "NOA", TRACON: "T75"}, // no approaches
			"KOTH": {Id: "KOTH", LocalCode: "OTH", TRACON: "OTH"}, // another TRACON's
		},
	}
	t.Cleanup(func() { db.DB = oldDB })

	s := NewTestSim(testLogger())
	s.State.Facility = "T75"
	approaches := map[string]*av.Approach{"I30": {}}
	s.State.Airports = map[av.ICAOAirportCode]*av.Airport{
		"KDEP": {Approaches: approaches},
		"KLCL": {Approaches: approaches},
		"KNOA": {},
		"KOTH": {Approaches: approaches},
	}

	for _, tc := range []struct {
		facility string
		exit     string
		local    bool
	}{
		{"T75", "LCL", true},
		{"T75", "NOA", false},
		{"T75", "OTH", false},
		{"T75", "GATE", false},
		{"ZMP", "LCL", false}, // a center scenario has no STARS
	} {
		s.State.Facility = tc.facility
		fp := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, DepartureAirport: "KDEP", ExitFix: tc.exit}
		s.associateFlightPlan(&Aircraft{}, fp)
		want := util.Select(tc.local, av.FlightTypeArrival, av.FlightTypeDeparture)
		if fp.TypeOfFlight != want || fp.LocalArrival != tc.local {
			t.Errorf("%s, exit %s: type %v, local arrival %v; want %v, %v", tc.facility, tc.exit,
				fp.TypeOfFlight, fp.LocalArrival, want, tc.local)
		}
	}

	// A plan that a controller entered names its departure airport only by
	// its entry fix.
	s.State.Facility = "T75"
	entered := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, EntryFix: "DEP", ExitFix: "LCL"}
	s.associateFlightPlan(&Aircraft{}, entered)
	if entered.TypeOfFlight != av.FlightTypeArrival || !entered.LocalArrival {
		t.Errorf("entered plan: type %v, local arrival %v; want an arrival", entered.TypeOfFlight, entered.LocalArrival)
	}

	// An arrival plan is left as it is.
	fp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, DepartureAirport: "KDEP", ExitFix: "LCL"}
	s.associateFlightPlan(&Aircraft{}, fp)
	if fp.LocalArrival {
		t.Error("arrival plan marked as a local arrival")
	}
}

// TestDeriveERAMFixPairNormalizesFix verifies that a coordination fix an
// arts_coordination rule names in full is stored on the flight plan as the
// 3-character id flight plans carry, so that the fix pairs, adapted fix
// criteria, and airspace awareness rules matching against it can.
func TestDeriveERAMFixPairNormalizesFix(t *testing.T) {
	coordSim := func(points map[string]SignificantPoint, fix string) *Sim {
		s := NewTestSim(testLogger())
		s.State.ERAMCoordination = &enroute.Coordination{
			Coord: &enroute.ArtsCoordEntry{
				RouteBased: []enroute.RouteRule{{Type: "string", ID: fix, DefaultFix: fix}},
			},
		}
		s.State.FacilityAdaptation = FacilityAdaptation{SignificantPoints: points}
		return s
	}

	for _, tc := range []struct {
		name   string
		points map[string]SignificantPoint
		fix    string
		want   string
	}{
		{"adapted short name", map[string]SignificantPoint{"BOSOX": {ShortName: "BOX"}}, "BOSOX", "BOX"},
		{"short name defaults to the first three characters",
			map[string]SignificantPoint{"ROBUCC": {}}, "ROBUCC", "ROB"},
		{"unadapted fix is left alone", nil, "ROBUCC", "ROBUCC"},
		{"already a 3-character id", map[string]SignificantPoint{"PVD": {}}, "PVD", "PVD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := coordSim(tc.points, tc.fix)

			ac := &Aircraft{DepartureAirport: "KBOS", ArrivalAirport: "KORD"}
			fp := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, Route: tc.fix}
			if res := s.deriveERAMFixPair(fp, ac); !res.OK || res.Fix != tc.want {
				t.Errorf("departure: got fix=%q ok=%v, want %q/true", res.Fix, res.OK, tc.want)
			}
			if fp.ExitFix != tc.want {
				t.Errorf("departure ExitFix = %q, want %q", fp.ExitFix, tc.want)
			}

			// An arrival's coordination fix lands on the entry side and is
			// normalized the same way.
			arrAc := &Aircraft{DepartureAirport: "KORD", ArrivalAirport: "KBOS"}
			arrFp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, Route: tc.fix}
			s.deriveERAMFixPair(arrFp, arrAc)
			if arrFp.EntryFix != tc.want {
				t.Errorf("arrival EntryFix = %q, want %q", arrFp.EntryFix, tc.want)
			}
		})
	}
}

// TestAssignedLevelForCoord verifies that ARTS coordination's "Assigned"
// altitude compares against the flight's actual operational level rather than
// always falling back to filed cruise, per fixPairLevel, when
// FlightPlan.AssignedAltitude hasn't been set yet (as for a TRACON-facility
// spawn).
func TestAssignedLevelForCoord(t *testing.T) {
	// Departures are unaffected: same as fixPairLevel (requested altitude).
	depFp := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, RequestedAltitude: 24000, AssignedAltitude: 10000}
	if got := assignedLevelForCoord(depFp, &Aircraft{}); got != 240 {
		t.Errorf("departure = %d, want 240 (fixPairLevel unchanged)", got)
	}

	// Arrival with AssignedAltitude already known (an ERAM-facility spawn) uses it directly.
	arrFp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, AssignedAltitude: 11000, RequestedAltitude: 35000}
	if got := assignedLevelForCoord(arrFp, &Aircraft{}); got != 110 {
		t.Errorf("arrival with AssignedAltitude = %d, want 110", got)
	}

	// Arrival with no AssignedAltitude (a TRACON-facility spawn) but a
	// waypoint altitude restriction derives the nav/route level instead of
	// falling back to filed cruise.
	wp := av.Waypoint{Fix: "FIXXX"}
	wp.SetAltitudeRestriction(av.MakeAtOrBelowAltitudeRestriction(8000))
	noAssignedFp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, RequestedAltitude: 35000}
	ac := &Aircraft{Nav: nav.Nav{
		Instructions: nav.Instructions{
			Waypoints: av.WaypointArray{wp},
		},
		FlightState: nav.FlightState{Altitude: 12000},
	}}
	if got := assignedLevelForCoord(noAssignedFp, ac); got != 80 {
		t.Errorf("arrival with restriction, no AssignedAltitude = %d, want 80 (nav/route derived)", got)
	}

	// No AssignedAltitude and no restrictions falls back to fixPairLevel (cruise).
	noDataFp := &FlightPlan{TypeOfFlight: av.FlightTypeOverflight, RequestedAltitude: 24000}
	if got := assignedLevelForCoord(noDataFp, &Aircraft{}); got != 240 {
		t.Errorf("overflight no data = %d, want 240 (fixPairLevel fallback)", got)
	}
}
