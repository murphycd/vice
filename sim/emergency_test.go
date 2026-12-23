// sim/emergency_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"strings"
	"testing"

	"github.com/mmp/vice/nav"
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
