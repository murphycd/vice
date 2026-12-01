// sim/handoffrelay_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/util"
)

// addRelayTestFlight adds a flight that owner works, at 8,000 north of D21's
// north area and flying into it, filed over BRWNZ to KCLE.
func addRelayTestFlight(t *testing.T, s *Sim, owner TCP) (*Aircraft, *FlightPlan) {
	t.Helper()
	ac, fp := addStripTestDeparture(t, s, owner)
	ac.Nav.FlightState.Position = math.Point2LL{-82.55, 42.8}
	ac.Nav.FlightState.NmPerLongitude = 44.6
	ac.Nav.Waypoints = []av.Waypoint{{Location: math.Point2LL{-83.0, 42.35}}}
	fp.Route = "PCW BRWNZ"
	fp.ArrivalAirport = "KCLE"
	fp.AssignedAltitude = 8000
	return ac, fp
}

// pilotStaysWith fails the test unless the pilot is on tcp's frequency with
// no frequency change or call to anyone pending.
func pilotStaysWith(t *testing.T, s *Sim, ac *Aircraft, tcp TCP) {
	t.Helper()
	if ac.ControllerFrequency != tcp {
		t.Errorf("the pilot is on %q's frequency, want %q's", ac.ControllerFrequency, tcp)
	}
	if slices.ContainsFunc(s.FutureFrequencyChanges, func(fc FutureFrequencyChange) bool {
		return fc.ADSBCallsign == ac.ADSBCallsign
	}) {
		t.Error("the pilot is to change frequency")
	}
	for to, pcs := range s.PendingContacts {
		if slices.ContainsFunc(pcs, func(pc PendingContact) bool { return pc.ADSBCallsign == ac.ADSBCallsign }) {
			t.Errorf("the pilot is to call %q", to)
		}
	}
}

// D21's 1E takes a BRWNZ arrival the human hands it and hands it straight
// back, which approves the point out; the pilot stays with the human.
func TestHandoffRelayHandsBack(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handoff func(s *Sim, acid ACID) error
	}{
		{"handed to D21 as a whole", func(s *Sim, acid ACID) error { return s.HandoffTrackToNeighbor("A", acid, "D21") }},
		{"handed to 1E", func(s *Sim, acid ACID) error { return s.HandoffTrack("A", acid, "DDD1E") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newNeighborHandoffTestSim()
			s.State.FacilityAdaptation.HandoffRelays = []HandoffRelay{{Controller: "DDD1E", Fix: "BRWNZ", HandBack: true}}
			ac, fp := addRelayTestFlight(t, s, "2A")
			ac.Nav.FlightState.Progress, fp.TypeOfFlight = nav.PhaseArrival, av.FlightTypeArrival

			if err := tc.handoff(s, fp.ACID); err != nil {
				t.Fatalf("handoff: %v", err)
			}
			if fp.HandoffController != "DDD1E" {
				t.Fatalf("handed off to %q, want DDD1E", fp.HandoffController)
			}

			acceptVirtualHandoffs(s)
			if fp.TrackingController != "DDD1E" || fp.HandoffController != "" {
				t.Fatalf("after the accept %q owns the track and %q is offered it, want DDD1E and no one",
					fp.TrackingController, fp.HandoffController)
			}
			if ho := s.Handoffs[fp.ACID]; ho.RelayTo != "2A" ||
				ho.AutoAcceptTime.Sub(s.State.SimTime) < 3*time.Second || ho.AutoAcceptTime.Sub(s.State.SimTime) > 8*time.Second {
				t.Errorf("relay %+v, want to 2A in 3 to 8 seconds", ho)
			}

			acceptVirtualHandoffs(s)
			if fp.TrackingController != "DDD1E" || fp.HandoffController != "2A" {
				t.Fatalf("%q owns the track and %q is offered it, want DDD1E handing it to 2A",
					fp.TrackingController, fp.HandoffController)
			}
			pilotStaysWith(t, s, ac, "2A")

			// The human's to accept: nothing accepts it for them.
			acceptVirtualHandoffs(s)
			if fp.TrackingController != "DDD1E" || fp.HandoffController != "2A" {
				t.Fatalf("the handback was answered for the human: %q owns the track, %q is offered it",
					fp.TrackingController, fp.HandoffController)
			}
			if err := s.AcceptHandoff("A", fp.ACID); err != nil {
				t.Fatalf("AcceptHandoff: %v", err)
			}
			if fp.TrackingController != "2A" {
				t.Errorf("%q owns the track after the human accepted it", fp.TrackingController)
			}
			pilotStaysWith(t, s, ac, "2A")
		})
	}
}

// A sector that takes an Erie arrival from the human hands it on to the
// neighbor at the position its neighbor_handoffs pick, while the pilot is
// still with the human; a departure isn't sent on course by it.
func TestHandoffRelayHandsOn(t *testing.T) {
	s := newNeighborHandoffTestSim()
	s.State.FacilityAdaptation.HandoffRelays = []HandoffRelay{{Controller: "14", ArrivalAirport: "KERI", HandOnTo: "D21"}}
	ac, fp := addRelayTestFlight(t, s, "2A")
	fp.Route = ""
	fp.ArrivalAirport = "KERI"

	if err := s.HandoffTrack("A", fp.ACID, "14"); err != nil {
		t.Fatalf("HandoffTrack: %v", err)
	}
	acceptVirtualHandoffs(s)
	if fp.TrackingController != "14" || fp.HandoffController != "" {
		t.Fatalf("after the accept %q owns the track and %q is offered it, want 14 and no one",
			fp.TrackingController, fp.HandoffController)
	}

	acceptVirtualHandoffs(s)
	if fp.HandoffController != "DDD1P" {
		t.Fatalf("14 handed it on to %q, want DDD1P, which owns the north area at 8,000", fp.HandoffController)
	}

	acceptVirtualHandoffs(s)
	if fp.TrackingController != "DDD1P" {
		t.Errorf("%q owns the track, want DDD1P", fp.TrackingController)
	}
	pilotStaysWith(t, s, ac, "2A")
	if len(s.FutureOnCourse) > 0 || len(s.DeferredOnCourse) > 0 {
		t.Error("the departure was sent on course while the human has the pilot")
	}
}

// A virtual controller keeps a track that no relay of its is for.
func TestHandoffRelayNotForTheTrack(t *testing.T) {
	for _, tc := range []struct {
		name   string
		relay  HandoffRelay
		owner  TCP // who has the track and the pilot
		to     TCP
		modify func(fp *FlightPlan)
	}{
		{"a flight without the fix", HandoffRelay{Controller: "DDD1E", Fix: "BRWNZ", HandBack: true}, "2A", "DDD1E",
			func(fp *FlightPlan) { fp.Route = "PSI J146 TPGUN" }},
		{"a flight landing elsewhere", HandoffRelay{Controller: "14", ArrivalAirport: "KERI", HandOnTo: "D21"}, "2A", "14",
			func(fp *FlightPlan) {}},
		{"another controller's relay", HandoffRelay{Controller: "15", ArrivalAirport: "KERI", HandOnTo: "D21"}, "2A", "14",
			func(fp *FlightPlan) { fp.ArrivalAirport = "KERI" }},
		{"a virtual controller's handoff", HandoffRelay{Controller: "14", ArrivalAirport: "KERI", HandOnTo: "D21"}, "15", "14",
			func(fp *FlightPlan) { fp.ArrivalAirport = "KERI" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newNeighborHandoffTestSim()
			s.State.FacilityAdaptation.HandoffRelays = []HandoffRelay{tc.relay}
			_, fp := addRelayTestFlight(t, s, tc.owner)
			tc.modify(fp)

			s.handoffTrack(fp, tc.to)
			for range 3 {
				acceptVirtualHandoffs(s)
			}
			if fp.TrackingController != tc.to || fp.HandoffController != "" {
				t.Errorf("%q owns the track and %q is offered it, want %q keeping it",
					fp.TrackingController, fp.HandoffController, tc.to)
			}
		})
	}
}

func TestValidateHandoffRelays(t *testing.T) {
	for _, tc := range []struct {
		name  string
		relay HandoffRelay
		want  string
	}{
		{"a handback", HandoffRelay{Controller: "D1E", Fix: "BRWNZ", HandBack: true}, ""},
		{"a hand on", HandoffRelay{Controller: "70", ArrivalAirport: "KERI", HandOnTo: "D21"}, ""},
		{"no controller", HandoffRelay{Fix: "BRWNZ", HandBack: true}, `must provide "controller"`},
		{"a fix in lower case", HandoffRelay{Controller: "D1E", Fix: "brwnz", HandBack: true}, `not "brwnz"`},
		{"an airport in lower case", HandoffRelay{Controller: "70", ArrivalAirport: "keri", HandBack: true}, `not "keri"`},
		{"neither handback nor hand on", HandoffRelay{Controller: "70", ArrivalAirport: "KERI"},
			`must provide "hand_back" or "hand_on_to"`},
		{"both", HandoffRelay{Controller: "70", HandBack: true, HandOnTo: "D21"}, `can't both be given`},
		{"a neighbor without neighbor_handoffs", HandoffRelay{Controller: "70", HandOnTo: "CLE"},
			`"hand_on_to" "CLE" is not in "neighbor_handoffs"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fc := &FacilityConfig{}
			fc.FacilityAdaptation.NeighborHandoffs = map[string]*NeighborHandoff{"D21": {}}
			fc.FacilityAdaptation.HandoffRelays = []HandoffRelay{tc.relay}
			var e util.ErrorLogger
			fc.validateHandoffRelays(&e)
			errs := e.String()
			if tc.want == "" {
				if e.HaveErrors() {
					t.Errorf("unexpected errors: %s", errs)
				}
				return
			}
			if !strings.Contains(errs, tc.want) || !strings.Contains(errs, "handoff_relays[0]") {
				t.Errorf("errors %q don't report %q under handoff_relays[0]", errs, tc.want)
			}
		})
	}
}

// The example in the facility engineering guide is read as documented.
func TestHandoffRelaysDocumentedExample(t *testing.T) {
	const example = `[
    { "controller": "D1E", "fix": "BRWNZ", "hand_back": true },
    { "controller": "70", "arrival_airport": "KERI", "hand_on_to": "BUF" }
]`
	fc := &FacilityConfig{}
	fc.FacilityAdaptation.NeighborHandoffs = map[string]*NeighborHandoff{"BUF": {}}
	if err := json.Unmarshal([]byte(example), &fc.FacilityAdaptation.HandoffRelays); err != nil {
		t.Fatal(err)
	}
	var e util.ErrorLogger
	fc.validateHandoffRelays(&e)
	if e.HaveErrors() {
		t.Fatalf("errors: %s", e.String())
	}
	want := []HandoffRelay{
		{Controller: "D1E", Fix: "BRWNZ", HandBack: true},
		{Controller: "70", ArrivalAirport: "KERI", HandOnTo: "BUF"},
	}
	if !slices.Equal(fc.FacilityAdaptation.HandoffRelays, want) {
		t.Errorf("read as %+v", fc.FacilityAdaptation.HandoffRelays)
	}
}
