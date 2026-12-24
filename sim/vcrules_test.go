// sim/vcrules_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/util"
)

// ruleTestAircraft adds a scenario overflight filed as filed, at alt and
// assigned assigned, on a heading of 270 if heading, on a route ONE TWO
// THREE south of it, talking to the human at 2A; a 6,000 foot restriction
// at THREE if restricted.
func ruleTestAircraft(s *Sim, filed av.TypeOfFlight, alt, assigned float32, heading, restricted bool) *Aircraft {
	ac := MakeTestAircraft("ABX1", "13L")
	ac.Nav.FlightState.Progress = nav.PhaseEnroute
	ac.CruiseAltitude = 34000
	ac.ControllerFrequency = "2A"
	ac.Nav.Approach = nav.Approach{}
	ac.Nav.Perf = db.DB.AircraftPerformance["A320"]
	ac.Nav.FlightState.Altitude = alt
	for i, fix := range []string{"ONE", "TWO", "THREE"} {
		wp := av.Waypoint{Fix: fix, Location: math.Point2LL{0, -float32(10*i) / 60}}
		if restricted && fix == "THREE" {
			wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(6000))
		}
		ac.Nav.Waypoints = append(ac.Nav.Waypoints, wp)
	}
	ac.Nav.Altitude = nav.Altitude{Assigned: &assigned}
	if heading {
		hdg := math.MagneticHeading(270)
		ac.Nav.Heading = nav.Heading{Assigned: &hdg}
	}
	ac.AssociateFlightPlan(&FlightPlan{ACID: "ABX1", TypeOfFlight: filed, TrackingController: "14"})
	s.Aircraft[ac.ADSBCallsign] = ac
	return ac
}

// handToVirtual has the human at 2A switch ac to the virtual controller at
// 14 and lets that controller act on the call.
func handToVirtual(s *Sim, ac *Aircraft) {
	s.contactController("A", ac, "14", 0)
	s.State.SimTime = s.State.SimTime.Add(20 * time.Second)
	s.processFutureFrequencyChanges()
	s.processVirtualControllerContacts()
	s.State.SimTime = s.State.SimTime.Add(30 * time.Second)
	s.processFutureOnCourse()
}

func assigned(t *testing.T, ac *Aircraft, want float32) {
	t.Helper()
	if got := ac.Nav.Altitude.Assigned; got == nil || *got != want {
		t.Errorf("assigned altitude %v, want %v", got, want)
	}
}

var climbOutRule = VirtualControllerRule{
	When: VirtualControllerCondition{Aircraft: []string{"overflight"}, FiledAs: []string{"departure"}},
	Do:   VirtualControllerAction{Altitude: altitudeCruise, Course: courseNow, CancelSpeed: true},
}

// Without rules a virtual controller leaves a scenario overflight filed as
// a departure as the human left it; with a rule for it, it climbs it to
// cruise and sends it back to its route.
func TestVirtualControllerRuleClimbsFiledDeparture(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rules []VirtualControllerRule
		filed av.TypeOfFlight
		climb bool
	}{
		{name: "no rules", filed: av.FlightTypeDeparture},
		{name: "rule", rules: []VirtualControllerRule{climbOutRule}, filed: av.FlightTypeDeparture, climb: true},
		{name: "rule, filed as an overflight", rules: []VirtualControllerRule{climbOutRule}, filed: av.FlightTypeOverflight},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStripTestSim()
			s.VirtualControllerRules = tc.rules
			ac := ruleTestAircraft(s, tc.filed, 23000, 23000, true, false)
			handToVirtual(s, ac)

			if ac.ControllerFrequency != "14" {
				t.Fatalf("pilot on %q, want 14", ac.ControllerFrequency)
			}
			assigned(t, ac, util.Select(tc.climb, float32(34000), 23000))
			if tc.climb != (ac.Nav.DeferredNavHeading != nil) {
				t.Errorf("going back on course %v, want %v", ac.Nav.DeferredNavHeading != nil, tc.climb)
			}
			// 5nm north of ONE, the aircraft is closest to the leg from ONE to TWO
			if want := util.Select(tc.climb, "TWO", "ONE"); ac.Nav.Waypoints[0].Fix != want {
				t.Errorf("route resumes at %s, want %s", ac.Nav.Waypoints[0].Fix, want)
			}
		})
	}
}

// A "clear_of_airspace" course climbs an aircraft a human handed over at
// once but turns it back on course only once it is out of the human's
// airspace: 1,000 feet above its top, or 2.5 NM past its lateral boundary.
func TestVirtualControllerRuleTurnsOnceClear(t *testing.T) {
	ring := []av.ScenarioPoint2LL{{Point2LL: math.Point2LL{-0.2, -0.1}}, {Point2LL: math.Point2LL{0.2, -0.1}},
		{Point2LL: math.Point2LL{0.2, 0.2}}, {Point2LL: math.Point2LL{-0.2, 0.2}}}
	rule := climbOutRule
	rule.Do.Course = courseClearOfAirspace
	for _, tc := range []struct {
		name     string
		alt      float32 // altitude when handed off
		stay     func(ac *Aircraft)
		leave    func(ac *Aircraft)
		airspace bool
	}{
		{name: "climbs out of the top", alt: 23000,
			stay:  func(ac *Aircraft) { ac.Nav.FlightState.Altitude = 23900 },
			leave: func(ac *Aircraft) { ac.Nav.FlightState.Altitude = 24000 }, airspace: true},
		{name: "leaves laterally", alt: 11500,
			stay:  func(ac *Aircraft) { ac.Nav.FlightState.Position = math.Point2LL{0.2 + 2.0/52, 5.0 / 60} },
			leave: func(ac *Aircraft) { ac.Nav.FlightState.Position = math.Point2LL{0.2 + 3.0/52, 5.0 / 60} }, airspace: true},
		{name: "no airspace defined", alt: 23000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStripTestSim()
			s.VirtualControllerRules = []VirtualControllerRule{rule}
			if tc.airspace {
				s.State.Airspace = map[ControlPosition]map[string][]av.ControllerAirspaceVolume{
					"2A": {"LOW": {{LowerLimit: 0, UpperLimit: 23000, Boundaries: [][]av.ScenarioPoint2LL{ring}}}},
				}
			}
			ac := ruleTestAircraft(s, av.FlightTypeDeparture, tc.alt, tc.alt, true, false)
			handToVirtual(s, ac)

			assigned(t, ac, 34000)
			if !tc.airspace {
				if ac.Nav.DeferredNavHeading == nil {
					t.Fatalf("not going back on course with no airspace to leave")
				}
				return
			}
			check := func(when string, turned bool) {
				t.Helper()
				if (ac.Nav.DeferredNavHeading != nil) != turned {
					t.Fatalf("%s: going back on course %v, want %v", when, !turned, turned)
				}
				if pending := len(s.FutureOnCourse) > 0; pending == turned {
					t.Fatalf("%s: turn still pending %v, want %v", when, pending, !turned)
				}
			}
			check("handed off", false)
			tc.stay(ac)
			s.State.SimTime = s.State.SimTime.Add(10 * time.Second)
			s.processFutureOnCourse()
			check("still inside", false)
			tc.leave(ac)
			s.State.SimTime = s.State.SimTime.Add(10 * time.Second)
			s.processFutureOnCourse()
			check("out of the airspace", true)
		})
	}
}

// A turn the rule still has to make is dropped once the pilot is back with
// a human, who may have vectored the aircraft since.
func TestVirtualControllerRuleVoidWithHuman(t *testing.T) {
	ring := []av.ScenarioPoint2LL{{Point2LL: math.Point2LL{-0.2, -0.1}}, {Point2LL: math.Point2LL{0.2, -0.1}},
		{Point2LL: math.Point2LL{0.2, 0.2}}, {Point2LL: math.Point2LL{-0.2, 0.2}}}
	rule := climbOutRule
	rule.Do.Course = courseClearOfAirspace
	s := newStripTestSim()
	s.VirtualControllerRules = []VirtualControllerRule{rule}
	s.State.Airspace = map[ControlPosition]map[string][]av.ControllerAirspaceVolume{
		"2A": {"LOW": {{LowerLimit: 0, UpperLimit: 23000, Boundaries: [][]av.ScenarioPoint2LL{ring}}}},
	}
	ac := ruleTestAircraft(s, av.FlightTypeDeparture, 23000, 23000, true, false)
	handToVirtual(s, ac)
	if len(s.FutureOnCourse) == 0 {
		t.Fatalf("no turn pending inside the airspace")
	}

	ac.ControllerFrequency = "2A"
	hdg := math.MagneticHeading(180)
	ac.Nav.Heading = nav.Heading{Assigned: &hdg}
	ac.Nav.FlightState.Altitude = 24000
	s.State.SimTime = s.State.SimTime.Add(10 * time.Second)
	s.processFutureOnCourse()

	if ac.Nav.DeferredNavHeading != nil {
		t.Errorf("turned back on course while with the human")
	}
	if len(s.FutureOnCourse) > 0 {
		t.Errorf("turn still pending")
	}
}

// "vertical" and "before_descent" leave an aircraft filed as a departure
// on its way down where it is: while it is descending, or when its
// destination is closer than a descent from its cruise altitude takes.
func TestVirtualControllerRuleBeforeDescent(t *testing.T) {
	rule := climbOutRule
	rule.When.Vertical = []string{"climbing", "level"}
	rule.When.BeforeDescent = true
	for _, tc := range []struct {
		name     string
		alt      float32
		assigned float32
		destNM   float32 // distance to the destination
		climb    bool
	}{
		{name: "descending", alt: 15000, assigned: 11000, destNM: 300},
		{name: "level within its descent", alt: 22000, assigned: 22000, destNM: 60},
		{name: "level short of its descent", alt: 22000, assigned: 22000, destNM: 200, climb: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStripTestSim()
			s.VirtualControllerRules = []VirtualControllerRule{rule}
			ac := ruleTestAircraft(s, av.FlightTypeDeparture, tc.alt, tc.assigned, true, false)
			ac.CruiseAltitude = 26000
			ac.Nav.FlightState.ArrivalAirportLocation = math.Point2LL{0, (5 - tc.destNM) / 60}
			ac.Nav.FlightState.ArrivalAirportElevation = 600
			handToVirtual(s, ac)

			assigned(t, ac, util.Select(tc.climb, float32(26000), tc.assigned))
			if tc.climb != (ac.Nav.DeferredNavHeading != nil) {
				t.Errorf("going back on course %v, want %v", ac.Nav.DeferredNavHeading != nil, tc.climb)
			}
		})
	}
}

// "last_restriction" descends an aircraft to the last altitude restriction
// on its route, only for the controllers, handing-off controllers and
// flight plans the rule names, and only when that is below it.
func TestVirtualControllerRuleLastRestriction(t *testing.T) {
	rule := VirtualControllerRule{
		When: VirtualControllerCondition{Controllers: []string{"tracon"}, From: []string{"human"},
			Aircraft: []string{"overflight"}, FiledAs: []string{"arrival"}},
		Do: VirtualControllerAction{Altitude: altitudeLastRestrict},
	}
	for _, tc := range []struct {
		name    string
		filed   av.TypeOfFlight
		center  bool
		alt     float32
		descend bool
	}{
		{name: "arrival to approach", filed: av.FlightTypeArrival, alt: 11000, descend: true},
		{name: "overflight", filed: av.FlightTypeOverflight, alt: 11000},
		{name: "arrival to center", filed: av.FlightTypeArrival, center: true, alt: 11000},
		{name: "already lower", filed: av.FlightTypeArrival, alt: 5000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStripTestSim()
			s.VirtualControllerRules = []VirtualControllerRule{rule}
			s.State.Controllers["14"].ERAMFacility = tc.center
			ac := ruleTestAircraft(s, tc.filed, tc.alt, tc.alt, false, true)
			handToVirtual(s, ac)

			assigned(t, ac, util.Select(tc.descend, float32(6000), tc.alt))
		})
	}
}

// A rule that does nothing keeps a departure from going on course.
func TestVirtualControllerRuleDoingNothing(t *testing.T) {
	s := newStripTestSim()
	s.VirtualControllerRules = []VirtualControllerRule{{When: VirtualControllerCondition{Aircraft: []string{"departure"}}}}
	ac := ruleTestAircraft(s, av.FlightTypeDeparture, 9000, 9000, true, false)
	makeTestDeparture(ac, "13L")
	handToVirtual(s, ac)

	assigned(t, ac, 9000)
	if ac.Nav.DeferredNavHeading != nil {
		t.Errorf("sent on course")
	}
}

func TestVirtualControllerRulesJSON(t *testing.T) {
	var rules []VirtualControllerRule
	src := `[{"when": {"controllers": ["1A", "tracon"], "from": ["human"], "vertical": ["level"]},
	          "do": {"altitude": 6000, "course": "now"}},
	         {"when": {"aircraft": ["sideways"], "filed_as": ["arrival"], "arrival_airports": ["KXXX"]},
	          "do": {"altitude": "down", "course": "later"}}]`
	if err := json.Unmarshal([]byte(src), &rules); err != nil {
		t.Fatal(err)
	}
	if feet, ok := rules[0].Do.Altitude.feet(); !ok || feet != 6000 {
		t.Errorf("altitude %q, want 6000 feet", rules[0].Do.Altitude)
	}

	var e util.ErrorLogger
	ValidateVirtualControllerRules(rules,
		func(tcp TCP) TCP { return util.Select(tcp == "1A", TCP("SSS1A"), tcp) },
		func(tcp TCP) bool { return tcp == "SSS1A" },
		func(ap av.ICAOAirportCode) bool { return ap == "KDTW" }, &e)
	if got := rules[0].When.Controllers; got[0] != "SSS1A" || got[1] != "tracon" {
		t.Errorf("controllers %v, want [SSS1A tracon]", got)
	}
	// aircraft, arrival_airports, altitude and course in the second rule
	if n := len(slices.Collect(e.Errors())); n != 4 {
		t.Errorf("%d errors, want 4: %s", n, e.String())
	}
}
