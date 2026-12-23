// sim/emergency_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"bytes"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/util"
)

// A stage with no transmission of its own says only what it asks for, and
// nothing at all when it asks for nothing that applies.
func TestEmergencyStageWithoutTransmission(t *testing.T) {
	for _, departing := range []bool{true, false} {
		s := newHandoffTestSim()
		ac, _ := newHandoffTestTrack(s, "TST400")
		makeTestDeparture(ac, "13L")
		ac.DepartureAirport, ac.ArrivalAirport = "KJFK", "KBOS"
		ac.Nav.FlightState.Progress = nav.PhaseEnroute
		ac.EmergencyState = &EmergencyState{
			Emergency: &Emergency{Stages: []EmergencyStage{{RequestReturn: true}}},
			Departing: departing,
		}

		s.runEmergencyStage(ac)

		calls := s.PendingContacts[TCP(ac.ControllerFrequency)]
		switch {
		case !departing && len(calls) != 0:
			t.Errorf("not departing: %d calls queued", len(calls))
		case departing && len(calls) != 1:
			t.Errorf("departing: %d calls queued, want 1", len(calls))
		case departing:
			if pt, err := s.renderContact(calls[0]); err != nil {
				t.Errorf("departing: %v", err)
			} else if strings.Contains(pt.Written, ", ,") {
				t.Errorf("departing: call has an empty part: %q", pt.Written)
			}
		}
	}
}

// newEnrouteTestTrack returns an associated aircraft of the given type at
// FL350 over the point, on the frequency of the human position 125.0 and
// flying its route with no approach to expect.
func newEnrouteTestTrack(s *Sim, acid ACID, aircraftType string, p math.Point2LL) *Aircraft {
	s.ScenarioDefaultConsolidation = PositionConsolidation{"125.0": nil}
	ac, fp := newHandoffTestTrack(s, acid)
	fp.TypeOfFlight = av.FlightTypeOverflight
	ac.AircraftType = aircraftType
	ac.DepartureAirport, ac.ArrivalAirport = "KORD", "KBOS"
	ac.Nav.Approach = nav.Approach{}
	ac.Nav.FlightState.Progress = nav.PhaseEnroute
	ac.Nav.FlightState.Position = p
	ac.Nav.FlightState.Altitude = 35000
	return ac
}

// addScenarioAirport adds the airport to the scenario's with the CIFP's
// approaches to it, their fixes located as the scenario loader does.
func addScenarioAirport(s *Sim, icao av.ICAOAirportCode) *av.Airport {
	dbap := db.DB.Airports[icao]
	ap := &av.Airport{Location: dbap.Location, Approaches: make(map[string]*av.Approach)}
	for id, appr := range dbap.Approaches {
		appr.Waypoints = util.MapSlice(appr.Waypoints, func(wps av.WaypointArray) av.WaypointArray {
			wps = slices.Clone(wps)
			for i := range wps {
				if p, ok := db.DB.LookupWaypoint(wps[i].Fix); ok {
					wps[i].Location = p
				}
			}
			return wps
		})
		ap.Approaches[id] = &appr
	}
	s.State.Airports[icao] = ap
	return ap
}

var (
	overKDTW = math.Point2LL{-83.3534, 42.2124}
	overKDET = math.Point2LL{-83.0099, 42.4092}
	overKONZ = math.Point2LL{-83.1612, 42.0992}
	overKPTK = math.Point2LL{-83.4205, 42.6656}
	overCYXU = math.Point2LL{-81.1490, 43.0328}
)

// Launch Control names an emergency's applicability as the file gives it.
func TestEmergencyApplicabilityString(t *testing.T) {
	if got := (EmergencyApplicabilityArrival | EmergencyApplicabilityEnroute).String(); got != "arrival,enroute" {
		t.Errorf("%q, want %q", got, "arrival,enroute")
	}
}

// "enroute" reaches an en route aircraft and a departure at its cruise
// altitude or more than 15 NM from its field, and no other aircraft, and
// the other kinds reach none of these.
func TestEmergencyEnrouteApplies(t *testing.T) {
	s := newHandoffTestSim()
	enroute := newEnrouteTestTrack(s, "TST100", "B738", overKDTW)
	arrival, _ := newHandoffTestTrack(s, "TST200")
	climbingOut, _ := newHandoffTestTrack(s, "TST300")
	makeTestDeparture(climbingOut, "22L")
	climbingOut.Nav.FlightState.DepartureAirportLocation = math.Offset2LL(climbingOut.Position(), 90, 10)
	departure, _ := newHandoffTestTrack(s, "TST400")
	makeTestDeparture(departure, "22L")
	departure.Nav.FlightState.DepartureAirportLocation = math.Offset2LL(departure.Position(), 90, 20)
	atCruise, _ := newHandoffTestTrack(s, "TST500")
	makeTestDeparture(atCruise, "22L")
	atCruise.Nav.FlightState.Progress = nav.PhaseEnroute
	atCruise.Nav.FlightState.DepartureAirportLocation = math.Offset2LL(atCruise.Position(), 90, 10)

	others := EmergencyApplicabilityDeparture | EmergencyApplicabilityArrival |
		EmergencyApplicabilityExternal | EmergencyApplicabilityApproach
	for _, tc := range []struct {
		name string
		ac   *Aircraft
		ea   EmergencyApplicability
		want bool
	}{
		{"enroute", enroute, EmergencyApplicabilityEnroute, true},
		{"enroute, other kinds", enroute, others, false},
		{"arrival", arrival, EmergencyApplicabilityEnroute, false},
		{"climbing out", climbingOut, EmergencyApplicabilityEnroute, false},
		{"departure 20 NM out", departure, EmergencyApplicabilityEnroute, true},
		{"departure 20 NM out, other kinds", departure, others, false},
		{"at cruise 10 NM out", atCruise, EmergencyApplicabilityEnroute, true},
	} {
		if got := tc.ea.Applies(tc.ac, true, true); got != tc.want {
			t.Errorf("%s: Applies %v, want %v", tc.name, got, tc.want)
		}
	}
}

// An en route emergency goes only to an aircraft whose pilot is on a human's
// frequency, has checked in and is staying there, and it starts at once.
func TestTriggerEnrouteEmergency(t *testing.T) {
	// The pilot comes over from the virtual controller N56 and has switched
	// to the human's frequency, but not yet checked in.
	switchToHuman := func(s *Sim, ac *Aircraft) {
		s.ControlPositions = map[TCP]*av.Controller{"N56": {}, "125.0": {}}
		ac.ControllerFrequency = "N56"
		s.enqueueControllerContact(ac, "125.0", "N56", 0)
		s.State.SimTime = s.FutureFrequencyChanges[0].Time.Add(time.Second)
		s.processFutureFrequencyChanges()
	}
	for _, tc := range []struct {
		name  string
		setup func(*Sim, *Aircraft)
		want  bool
	}{
		{"on a human's frequency", func(*Sim, *Aircraft) {}, true},
		{"on a virtual controller's frequency", func(s *Sim, ac *Aircraft) {
			s.ControlPositions = map[TCP]*av.Controller{"N56": {}}
			ac.ControllerFrequency = "N56"
		}, false},
		{"no flight plan", func(s *Sim, ac *Aircraft) { ac.DisassociateFlightPlan() }, false},
		{"between frequencies", func(s *Sim, ac *Aircraft) { s.setControllerFrequency(ac, "") }, false},
		{"leaving the frequency", func(s *Sim, ac *Aircraft) { s.leaveFrequency(ac, 0) }, false},
		{"before checking in", switchToHuman, false},
		{"checked in", func(s *Sim, ac *Aircraft) {
			switchToHuman(s, ac)
			s.State.SimTime = s.State.SimTime.Add(10 * time.Second)
			if sayNextContact(s, []TCP{"125.0"}) == nil {
				t.Fatal("no check-in")
			}
		}, true},
		{"departure 20 NM out", func(s *Sim, ac *Aircraft) {
			makeTestDeparture(ac, "22L")
			ac.DepartureContactAltitude = -1 // checked in with departure
			ac.Nav.FlightState.DepartureAirportLocation = math.Offset2LL(ac.Position(), 270, 20)
		}, true},
	} {
		s := newHandoffTestSim()
		addScenarioAirport(s, "KDTW")
		ac := newEnrouteTestTrack(s, "TST100", "B738", overKDTW)
		tc.setup(s, ac)
		s.State.Emergencies = []Emergency{{
			Name:         "Medical",
			ApplicableTo: EmergencyApplicabilityEnroute,
			Weight:       1,
			Stages:       []EmergencyStage{{Transmission: "medical emergency", RequestDivert: true}},
		}}

		triggered := s.triggerEmergency(0)

		if triggered != tc.want || (ac.EmergencyState != nil) != tc.want {
			t.Errorf("%s: triggered %v, emergency state %+v", tc.name, triggered, ac.EmergencyState)
		}
		if diverted := ac.ArrivalAirport == "KDTW"; diverted != tc.want {
			t.Errorf("%s: destination %s", tc.name, ac.ArrivalAirport)
		}
	}
}

// An en route aircraft that asks to divert heads for the nearest suitable
// scenario airport and asks for it on the frequency it is on, as a return
// when that is where it took off. One that was climbing out when the
// emergency started returns instead, or with no return asked for, flies on.
// An arrival carries on to land where it was going, and one with no airport
// near enough only makes its call.
func TestEmergencyDivert(t *testing.T) {
	medical := EmergencyStage{Transmission: "medical emergency", RequestReturn: true, RequestDivert: true}
	run := func(s *Sim, ac *Aircraft, stage EmergencyStage, departing bool) string {
		ac.EmergencyState = &EmergencyState{Emergency: &Emergency{Stages: []EmergencyStage{stage}}, Departing: departing}
		s.runEmergencyStage(ac)
		calls := s.PendingContacts[TCP(ac.ControllerFrequency)]
		if len(calls) != 1 {
			t.Errorf("%s: %d calls queued, want 1", ac.ADSBCallsign, len(calls))
			return ""
		}
		pt, err := s.renderContact(calls[0])
		if err != nil {
			t.Errorf("%s: %v", ac.ADSBCallsign, err)
			return ""
		}
		return pt.Written
	}

	s := newHandoffTestSim()
	addScenarioAirport(s, "KDTW")
	ac := newEnrouteTestTrack(s, "TST100", "B738", overKDTW)
	call := run(s, ac, medical, false)
	if ac.ArrivalAirport != "KDTW" || ac.Nav.FlightState.ArrivalAirport.Fix != "KDTW" {
		t.Errorf("en route: diverting to %s (nav %s), want KDTW", ac.ArrivalAirport,
			ac.Nav.FlightState.ArrivalAirport.Fix)
	}
	if len(ac.Nav.Waypoints) != 1 || ac.Nav.Waypoints[0].Fix != "KDTW" {
		t.Errorf("en route: waypoints %v, want KDTW alone", ac.Nav.Waypoints)
	}
	if ac.Phase() != nav.PhaseArrival {
		t.Errorf("en route: phase %s after diverting, want arrival", ac.Phase())
	}
	if !strings.Contains(call, "divert") {
		t.Errorf("en route: %q doesn't ask to divert", call)
	}

	s = newHandoffTestSim()
	addScenarioAirport(s, "KDTW")
	ac = newEnrouteTestTrack(s, "TST110", "B738", math.Offset2LL(overKDTW, 90, 20))
	ac.DepartureAirport = "KDTW"
	if call := run(s, ac, medical, false); ac.ArrivalAirport != "KDTW" || !strings.Contains(call, "return to") {
		t.Errorf("en route from KDTW: going to %s, call %q; want a return to KDTW", ac.ArrivalAirport, call)
	}

	s = newHandoffTestSim()
	addScenarioAirport(s, "KDTW")
	ac = newEnrouteTestTrack(s, "TST200", "B738", overKDTW)
	run(s, ac, medical, true)
	if ac.ArrivalAirport != "KORD" {
		t.Errorf("departing: going to %s, want its departure airport KORD", ac.ArrivalAirport)
	}

	s = newHandoffTestSim()
	addScenarioAirport(s, "KDTW")
	ac = newEnrouteTestTrack(s, "TST210", "B738", overKDTW)
	run(s, ac, EmergencyStage{Transmission: "medical emergency", RequestDivert: true}, true)
	if ac.ArrivalAirport != "KBOS" {
		t.Errorf("departing, no return asked for: diverted to %s", ac.ArrivalAirport)
	}

	s = newHandoffTestSim()
	addScenarioAirport(s, "KDTW")
	ac, _ = newHandoffTestTrack(s, "TST300")
	ac.Nav.FlightState.Position = overKDTW
	run(s, ac, medical, false)
	if ac.ArrivalAirport != "KJFK" {
		t.Errorf("arrival: diverted to %s", ac.ArrivalAirport)
	}

	s = newHandoffTestSim()
	addScenarioAirport(s, "KDTW")
	ac = newEnrouteTestTrack(s, "TST400", "B738", math.Point2LL{-71.0096, 42.3656}) // over KBOS
	run(s, ac, medical, false)
	if ac.ArrivalAirport != "KBOS" {
		t.Errorf("far away: diverted to %s", ac.ArrivalAirport)
	}
}

// The divert airport is a scenario airport within 200 NM with an approach
// and a tower that is open, and a runway long enough: Coleman Young's 5,091
// ft suits a business jet and not an airliner, Pontiac's 6,504 ft an
// airliner and not a heavy. A runway of unknown length is taken to be long
// enough.
func TestDivertAirport(t *testing.T) {
	for _, tc := range []struct {
		name         string
		aircraftType string
		at           math.Point2LL
		airports     []av.ICAOAirportCode
		setup        func(*Sim)
		want         av.ICAOAirportCode
	}{
		{"business jet", "C56X", overKDET, []av.ICAOAirportCode{"KDET", "KDTW"}, nil, "KDET"},
		{"airliner", "B738", overKDET, []av.ICAOAirportCode{"KDET", "KDTW"}, nil, "KDTW"},
		{"airliner at Pontiac", "B738", overKPTK, []av.ICAOAirportCode{"KPTK", "KDTW"}, nil, "KPTK"},
		{"heavy at Pontiac", "B77W", overKPTK, []av.ICAOAirportCode{"KPTK", "KDTW"}, nil, "KDTW"},
		{"no tower", "C56X", overKONZ, []av.ICAOAirportCode{"KONZ", "KDTW"}, nil, "KDTW"},
		{"no approaches", "C56X", overKDET, []av.ICAOAirportCode{"KDET", "KDTW"},
			func(s *Sim) { clear(s.State.Airports["KDET"].Approaches) }, "KDTW"},
		{"runway length unknown", "B738", overCYXU, []av.ICAOAirportCode{"CYXU", "KDTW"},
			func(s *Sim) {
				s.State.Airports["CYXU"].Approaches["I27"] = &av.Approach{Type: av.ILSApproach, Runway: "27"}
			}, "CYXU"},
		{"170 NM away", "B738", math.Offset2LL(overKDTW, 0, 170), []av.ICAOAirportCode{"KDTW"}, nil, "KDTW"},
		{"230 NM away", "B738", math.Offset2LL(overKDTW, 0, 230), []av.ICAOAirportCode{"KDTW"}, nil, ""},
		{"none", "B738", overKDTW, nil, nil, ""},
	} {
		s := newHandoffTestSim()
		for _, icao := range tc.airports {
			addScenarioAirport(s, icao)
		}
		if tc.setup != nil {
			tc.setup(s)
		}
		ac := newEnrouteTestTrack(s, "TST100", tc.aircraftType, tc.at)
		if ap, _ := s.divertAirport(ac); ap != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, ap, tc.want)
		}
	}
}

// A diverted aircraft can be told to expect an approach at the airport it
// diverts to and cleared for it.
func TestDivertedAircraftClearedForApproach(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	s.ScenarioDefaultConsolidation = PositionConsolidation{"125.0": nil}
	ap := addScenarioAirport(s, "KDTW")
	var id string
	for name, appr := range util.SortedMap(ap.Approaches) {
		if appr.Type == av.ILSApproach {
			id = name
			break
		}
	}
	if id == "" {
		t.Fatal("no ILS approach to KDTW in the CIFP")
	}
	fix := ap.Approaches[id].Waypoints[0][0]

	ac := s.Aircraft[callsign]
	ac.ArrivalAirport = "KBOS"
	ac.Nav.Approach = nav.Approach{}
	ac.Nav.FlightState.Progress = nav.PhaseEnroute
	ac.Nav.FlightState.Position = math.Point2LL{fix.Location[0], fix.Location[1] + 10.0/60}
	ac.Nav.FlightState.NmPerLongitude = math.NMPerLongitudeAt(fix.Location)
	ac.Nav.FlightState.Altitude = 8000
	ac.EmergencyState = &EmergencyState{Emergency: &Emergency{Stages: []EmergencyStage{{RequestDivert: true}}}}
	s.runEmergencyStage(ac)
	if ac.ArrivalAirport != "KDTW" {
		t.Fatalf("diverted to %q, want KDTW", ac.ArrivalAirport)
	}

	for _, command := range []string{"E" + id, "D" + fix.Fix, "C" + id} {
		s.RunControlCommands(E2ETCW(), callsign, command, 0, 0, "", false)
	}
	if ac.Nav.Approach.AssignedId != id || !ac.Nav.Approach.EffectivelyCleared() {
		t.Errorf("expecting %q, cleared %v; want cleared for %s", ac.Nav.Approach.AssignedId,
			ac.Nav.Approach.EffectivelyCleared(), id)
	}
}

// A diverted aircraft sent to a virtual controller leaves the sim once its
// pilot calls them, as an arrival does at its route's /delete. One cleared
// for an approach stays to fly it, and so does one whose emergency didn't
// divert it.
func TestDivertedAircraftLeavesWithVirtualController(t *testing.T) {
	for _, tc := range []struct {
		name     string
		divert   bool
		cleared  bool
		wantGone bool
	}{
		{"diverted", true, false, true},
		{"diverted, cleared for an approach", true, true, false},
		{"not diverted", false, false, false},
	} {
		s := newHandoffTestSim()
		s.STARSComputer = makeSTARSComputer("TEST")
		s.ControlPositions = map[TCP]*av.Controller{"125.0": {}, "N56": {}}
		addScenarioAirport(s, "KDTW")
		ac := newEnrouteTestTrack(s, "TST100", "B738", math.Offset2LL(overKDTW, 90, 40))
		ac.EmergencyState = &EmergencyState{Emergency: &Emergency{
			Stages: []EmergencyStage{{Transmission: "medical emergency", RequestDivert: tc.divert}}}}
		s.runEmergencyStage(ac)
		if diverted := ac.ArrivalAirport == "KDTW"; diverted != tc.divert {
			t.Fatalf("%s: going to %q", tc.name, ac.ArrivalAirport)
		}
		ac.Nav.Approach.Cleared = tc.cleared

		if res := s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, "CTN56", 0, 0, ""); res.Error != nil {
			t.Fatalf("%s: CTN56: %v", tc.name, res.Error)
		}
		s.State.SimTime = s.State.SimTime.Add(15 * time.Second)
		s.processFutureFrequencyChanges()
		s.processVirtualControllerContacts()

		if _, ok := s.Aircraft[ac.ADSBCallsign]; ok == tc.wantGone {
			t.Errorf("%s: in the sim %v, want %v", tc.name, ok, !tc.wantGone)
		}
	}
}

// A VFR that took off here and has flight following is talking to the
// controller already: its en route emergency starts at once, and nothing
// tries to check it in with departure afterwards.
func TestEnrouteEmergencyVFRFlightFollowing(t *testing.T) {
	var errs bytes.Buffer
	s, callsign := newCommandTestSim(t)
	s.lg = &log.Logger{Logger: slog.New(slog.NewTextHandler(&errs, &slog.HandlerOptions{Level: slog.LevelError}))}
	s.ScenarioDefaultConsolidation = PositionConsolidation{"125.0": nil}
	s.State.Controllers["125.0"] = &av.Controller{}
	ac := s.Aircraft[callsign]
	ac.FlightPlan.TrackingController = "125.0"
	ac.FlightRules = av.FlightRulesVFR
	ac.DepartureRunway = "22L" // what InitializeVFRDeparture sets; DepartureContactAltitude stays 0
	ac.ArrivalAirport = "KBOS"
	ac.Nav.Approach = nav.Approach{}
	ac.Nav.FlightState.Progress = nav.PhaseEnroute
	s.State.Emergencies = []Emergency{{Name: "Medical", ApplicableTo: EmergencyApplicabilityEnroute, Weight: 1,
		Stages: []EmergencyStage{{Transmission: "medical emergency"}}}}

	if !s.triggerEmergency(0) {
		t.Fatal("no emergency")
	}
	if n := len(s.PendingContacts["125.0"]); n != 1 {
		t.Errorf("%d calls queued, want the emergency's", n)
	}
	for range 5 {
		s.State.SimTime = s.State.SimTime.Add(time.Second)
		s.updateState()
	}
	if errs.Len() > 0 {
		t.Errorf("errors logged:\n%s", errs.String())
	}
}
