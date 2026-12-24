// sim/handoffrelay.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// This file implements handoffs that a virtual controller takes from a
// human and hands straight on, before the pilot leaves the human. Handed
// back to the human, who keeps the pilot, the track approves a point out:
// a TRACON that a center sector descends an arrival through takes the
// handoff and flashes it back. Handed on to a neighbor, it is a flash
// through: a sector takes an arrival for an airport beyond it and hands it
// on to the approach control there, and the human switches the pilot to
// them.

// HandoffRelay has Controller, a virtual controller, hand on a track it
// accepts from a human when the flight has Fix in its route and lands at
// ArrivalAirport, those of the two that are given. HandBack hands the track
// back to the human and HandOnTo hands it on to the neighbor with that
// handoff id, at the position its neighbor_handoffs pick.
type HandoffRelay struct {
	Controller     TCP                `json:"controller"`
	Fix            string             `json:"fix,omitempty"`
	ArrivalAirport av.ICAOAirportCode `json:"arrival_airport,omitempty"`
	HandBack       bool               `json:"hand_back,omitempty"`
	HandOnTo       string             `json:"hand_on_to,omitempty"`
}

// validateHandoffRelays checks the facility's handoff_relays as far as it
// can without locations or the neighbors' positions.
func (fc *FacilityConfig) validateHandoffRelays(e *util.ErrorLogger) {
	for i, r := range fc.FacilityAdaptation.HandoffRelays {
		e.Push(fmt.Sprintf("handoff_relays[%d]", i))
		if r.Controller == "" {
			e.ErrorString(`must provide "controller"`)
		}
		if r.Fix != "" && (!av.IsNamedFix(r.Fix) || strings.ToUpper(r.Fix) != r.Fix) {
			e.ErrorString(`"fix" must be the name of a fix in capitals, not %q`, r.Fix)
		}
		if ap := string(r.ArrivalAirport); strings.ToUpper(ap) != ap {
			e.ErrorString(`"arrival_airport" must be in capitals, not %q`, ap)
		}
		switch {
		case r.HandBack && r.HandOnTo != "":
			e.ErrorString(`"hand_back" and "hand_on_to" can't both be given`)
		case !r.HandBack && r.HandOnTo == "":
			e.ErrorString(`must provide "hand_back" or "hand_on_to"`)
		case r.HandOnTo != "" && fc.FacilityAdaptation.NeighborHandoffs[r.HandOnTo] == nil:
			e.ErrorString(`"hand_on_to" %q is not in "neighbor_handoffs"`, r.HandOnTo)
		}
		e.Pop()
	}
}

// finalize checks that the fix and the airport are known.
func (r HandoffRelay) finalize(loc av.Locator, e *util.ErrorLogger) {
	if r.Fix != "" {
		if _, ok := loc.Locate(r.Fix); !ok {
			e.ErrorString(`unknown fix %q%s`, r.Fix, av.SuggestFixes(loc, r.Fix, math.Point2LL{}))
		}
	}
	if r.ArrivalAirport != "" {
		if _, ok := loc.Locate(string(r.ArrivalAirport)); !ok {
			e.ErrorString(`unknown airport %q`, r.ArrivalAirport)
		}
	}
}

// matches reports whether the relay is for the flight.
func (r HandoffRelay) matches(fp *FlightPlan, ac *Aircraft) bool {
	return (r.Fix == "" || slices.Contains(flightRouteFixes(fp, ac), r.Fix)) &&
		(r.ArrivalAirport == "" || fp.ArrivalAirport == r.ArrivalAirport)
}

// handoffRelay returns the relay that the virtual controller to carries out
// now that it has accepted the track from from, by the first of the
// facility's handoff_relays for it and the flight. There is none unless
// from is a human's position. The controller hands the track on a few
// seconds later, as a controller would once the accept is entered.
func (s *Sim) handoffRelay(fp *FlightPlan, ac *Aircraft, from, to TCP) (Handoff, bool) {
	if !s.ScenarioDefaultConsolidation.IsHumanPosition(from) {
		return Handoff{}, false
	}
	relays := s.State.FacilityAdaptation.HandoffRelays
	i := slices.IndexFunc(relays, func(r HandoffRelay) bool { return r.Controller == to && r.matches(fp, ac) })
	if i == -1 {
		return Handoff{}, false
	}

	relayTo := from
	if r := relays[i]; !r.HandBack {
		// The neighbor's position is picked from the aircraft's path.
		nh := s.State.FacilityAdaptation.NeighborHandoffs[r.HandOnTo]
		if nh == nil || ac == nil {
			return Handoff{}, false
		}
		var how string
		relayTo, how = nh.receivingController(fp, ac)
		if s.lg != nil {
			s.lg.Infof("neighbor handoff: %s from %s to %s by %s: %s", fp.ACID, to, r.HandOnTo, how, relayTo)
		}
	}
	return Handoff{
		AutoAcceptTime: s.State.SimTime.Add(s.Rand.DurationRange(3*time.Second, 8*time.Second)),
		RelayTo:        relayTo,
	}, true
}

// relayHandoff has the virtual controller that owns the track hand it to
// to, unless the track has been handed off or taken by a human since the
// controller accepted it.
func (s *Sim) relayHandoff(fp *FlightPlan, to TCP) {
	if fp.HandoffController != "" || !s.isVirtualController(fp.TrackingController) {
		return
	}
	s.handoffTrack(fp, to)
}
