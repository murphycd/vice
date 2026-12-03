// sim/vcrules.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// This file implements a scenario's "virtual_controller_rules": what a
// virtual controller does when a pilot calls it. Without them a virtual
// controller sends a departure on course (climbs it to cruise, cancels its
// assigned speed and turns it to its exit) and leaves everything else as it
// is; with them, the scenario says, so that what one scenario needs does
// not change how others fly.

// VirtualControllerRule is one of a scenario's virtual_controller_rules.
// The rules are tried in order when a pilot calls a virtual controller, and
// the first whose When holds is carried out. If none holds, the controller
// does what it does without rules.
type VirtualControllerRule struct {
	When VirtualControllerCondition `json:"when"`
	Do   VirtualControllerAction    `json:"do"`
}

// VirtualControllerCondition is when a rule applies. Every field that is
// given must hold; a list holds when any of its entries does.
type VirtualControllerCondition struct {
	// Controllers are the virtual controllers the rule is for: positions,
	// "tracon" for any TRACON position or "center" for any center sector.
	Controllers []string `json:"controllers,omitempty"`
	// From is who handed the aircraft over: "human", "virtual", "none" (it
	// talked to nobody before), or positions.
	From []string `json:"from,omitempty"`
	// Aircraft is what the scenario launched it as: "departure",
	// "arrival" or "overflight".
	Aircraft []string `json:"aircraft,omitempty"`
	// FiledAs is its flight plan's type of flight, which a scenario
	// overflight takes from its "flight_type".
	FiledAs []string `json:"filed_as,omitempty"`
	// Vertical is what it is doing when it calls: "climbing", "descending"
	// or "level".
	Vertical          []string             `json:"vertical,omitempty"`
	DepartureAirports []av.ICAOAirportCode `json:"departure_airports,omitempty"`
	ArrivalAirports   []av.ICAOAirportCode `json:"arrival_airports,omitempty"`
	// BeforeDescent holds while the aircraft is farther from its arrival
	// airport than a descent from its cruise altitude takes, three miles
	// for each thousand feet.
	BeforeDescent bool `json:"before_descent,omitempty"`
}

// VirtualControllerAction is what the controller does, 10-25 seconds after
// the pilot calls. A rule that does nothing stops the rules after it, and
// the default, from applying.
type VirtualControllerAction struct {
	// Altitude is "cruise" to climb an aircraft below its cruise altitude
	// to it, "last_restriction" to descend it to the last altitude
	// restriction on its route if that is below it, or a number of feet.
	Altitude RuleAltitude `json:"altitude,omitempty"`
	// Course is "now" to turn an aircraft on a heading back to its route,
	// or "clear_of_airspace" to wait until it is clear of the airspace of
	// the human controller who handed it over (1,000 feet past its top or
	// floor, or 2.5 NM past its side, by the scenario's "airspace"; ten
	// minutes at most). An aircraft not on a heading is already on course.
	Course string `json:"course,omitempty"`
	// CancelSpeed cancels the speed a controller assigned it.
	CancelSpeed bool `json:"cancel_speed,omitempty"`
}

// RuleAltitude is a VirtualControllerAction's altitude: "cruise",
// "last_restriction", or feet, which the JSON may give as a number.
type RuleAltitude string

func (r *RuleAltitude) UnmarshalJSON(b []byte) error {
	var feet int
	if err := json.Unmarshal(b, &feet); err == nil {
		*r = RuleAltitude(strconv.Itoa(feet))
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf(`"altitude" must be "cruise", "last_restriction" or feet, not %s`, b)
	}
	*r = RuleAltitude(s)
	return nil
}

// feet returns the altitude when it is a number of feet.
func (r RuleAltitude) feet() (int, bool) {
	f, err := strconv.Atoi(string(r))
	return f, err == nil
}

const (
	courseNow             = "now"
	courseClearOfAirspace = "clear_of_airspace"
	altitudeCruise        = "cruise"
	altitudeLastRestrict  = "last_restriction"
)

// ValidateVirtualControllerRules checks rules and writes each of their
// controllers as resolve has it (a short id as the position it names).
// isPosition reports whether a controller is one of the facility's
// positions and isAirport whether an airport is known.
func ValidateVirtualControllerRules(rules []VirtualControllerRule, resolve func(TCP) TCP, isPosition func(TCP) bool,
	isAirport func(av.ICAOAirportCode) bool, e *util.ErrorLogger) {
	checkWords := func(field string, list []string, words ...string) {
		for _, w := range list {
			if !slices.Contains(words, w) {
				e.ErrorString(`%q: %q is not one of %q`, field, w, words)
			}
		}
	}
	checkPositions := func(field string, list []string, words ...string) {
		for i, p := range list {
			if slices.Contains(words, p) {
				continue
			}
			if r := resolve(TCP(p)); isPosition(r) {
				list[i] = string(r)
			} else {
				e.ErrorString(`%q: %q is not a position or one of %q`, field, p, words)
			}
		}
	}
	checkAirports := func(field string, list []av.ICAOAirportCode) {
		for _, ap := range list {
			if !isAirport(ap) {
				e.ErrorString(`%q: unknown airport %q`, field, ap)
			}
		}
	}
	types := []string{"departure", "arrival", "overflight"}

	for i := range rules {
		e.Push(fmt.Sprintf("virtual_controller_rules[%d]", i))
		w, d := &rules[i].When, rules[i].Do
		checkPositions("controllers", w.Controllers, "tracon", "center")
		checkPositions("from", w.From, "human", "virtual", "none")
		checkWords("aircraft", w.Aircraft, types...)
		checkWords("filed_as", w.FiledAs, types...)
		checkWords("vertical", w.Vertical, "climbing", "descending", "level")
		checkAirports("departure_airports", w.DepartureAirports)
		checkAirports("arrival_airports", w.ArrivalAirports)

		if _, ok := d.Altitude.feet(); !ok && d.Altitude != "" && d.Altitude != altitudeCruise &&
			d.Altitude != altitudeLastRestrict {
			e.ErrorString(`"altitude" must be %q, %q or feet, not %q`, altitudeCruise, altitudeLastRestrict, d.Altitude)
		}
		if d.Course != "" && d.Course != courseNow && d.Course != courseClearOfAirspace {
			e.ErrorString(`"course" must be %q or %q, not %q`, courseNow, courseClearOfAirspace, d.Course)
		}
		e.Pop()
	}
}

// virtualControllerRule returns the first of the scenario's rules for an
// aircraft calling the virtual controller tcp, having been handed over by
// from, and its index; nil if none applies.
func (s *Sim) virtualControllerRule(ac *Aircraft, tcp, from ControlPosition) (int, *VirtualControllerRule) {
	for i := range s.VirtualControllerRules {
		if r := &s.VirtualControllerRules[i]; s.ruleApplies(r.When, ac, tcp, from) {
			return i, r
		}
	}
	return -1, nil
}

func (s *Sim) ruleApplies(w VirtualControllerCondition, ac *Aircraft, tcp, from ControlPosition) bool {
	anyOf := func(list []string, match func(string) bool) bool {
		return len(list) == 0 || slices.ContainsFunc(list, match)
	}
	if !anyOf(w.Controllers, func(c string) bool {
		switch c {
		case "tracon":
			return s.isTRACONController(tcp)
		case "center":
			return !s.isTRACONController(tcp)
		default:
			return ControlPosition(c) == tcp || s.State.ResolveController(ControlPosition(c)) == tcp
		}
	}) {
		return false
	}
	if !anyOf(w.From, func(f string) bool {
		switch f {
		case "human":
			return from != "" && !s.isVirtualController(from)
		case "virtual":
			return from != "" && s.isVirtualController(from)
		case "none":
			return from == ""
		default:
			return from != "" && (ControlPosition(f) == from || s.State.ResolveController(ControlPosition(f)) == from)
		}
	}) {
		return false
	}
	if !anyOf(w.Aircraft, func(t string) bool { return t == ac.TypeOfFlight.String() }) {
		return false
	}
	fp := s.aircraftFlightPlan(ac)
	if len(w.FiledAs) > 0 && (fp == nil || !slices.Contains(w.FiledAs, fp.TypeOfFlight.String())) {
		return false
	}
	if !anyOf(w.Vertical, func(v string) bool { return v == verticalState(ac) }) {
		return false
	}
	if len(w.DepartureAirports) > 0 && (fp == nil || !slices.Contains(w.DepartureAirports, fp.DepartureAirport)) {
		return false
	}
	if len(w.ArrivalAirports) > 0 && (fp == nil || !slices.Contains(w.ArrivalAirports, fp.ArrivalAirport)) {
		return false
	}
	return !w.BeforeDescent || beforeDescent(ac)
}

// verticalState returns whether ac is "climbing", "descending" or "level":
// whether the altitude it is flying to is more than 100 feet away.
func verticalState(ac *Aircraft) string {
	target, _, _ := ac.Nav.TargetAltitude()
	switch alt := ac.Altitude(); {
	case target > alt+100:
		return "climbing"
	case target < alt-100:
		return "descending"
	default:
		return "level"
	}
}

// descentNMPerThousandFeet is the distance a descent takes, three miles for
// each thousand feet.
const descentNMPerThousandFeet = 3

// beforeDescent reports whether ac is farther from its arrival airport than
// a descent from its cruise altitude takes. It is when its arrival airport
// is unknown.
func beforeDescent(ac *Aircraft) bool {
	fs := &ac.Nav.FlightState
	if fs.ArrivalAirportLocation.IsZero() {
		return true
	}
	descent := (float32(ac.CruiseAltitude) - fs.ArrivalAirportElevation) / 1000 * descentNMPerThousandFeet
	return math.NMDistance2LL(fs.Position, fs.ArrivalAirportLocation) > descent
}

// enqueueVirtualControllerRule has the virtual controller carry out the
// scenario's rule i for ac, which from handed over, as soon as it would send
// a departure on course.
func (s *Sim) enqueueVirtualControllerRule(ac *Aircraft, i int, from ControlPosition) {
	if s.isVirtualController(from) {
		from = ""
	}
	do := s.VirtualControllerRules[i].Do
	wait := s.Rand.DurationRange(10*time.Second, 25*time.Second)
	s.lg.Info("virtual controller rule", slog.String("adsb_callsign", string(ac.ADSBCallsign)), slog.Int("rule", i))
	s.FutureOnCourse = append(s.FutureOnCourse,
		FutureOnCourse{ADSBCallsign: ac.ADSBCallsign, Time: s.State.SimTime.Add(wait), Do: &do, From: from})
}

// carryOutVirtualControllerAction gives ac the altitude and speed of the
// rule oc carries, then turns it on course as the rule says, and reports
// whether the turn is still to come.
func (s *Sim) carryOutVirtualControllerAction(ac *Aircraft, oc *FutureOnCourse) bool {
	do := oc.Do
	if !oc.Started {
		oc.Started = true
		s.ruleAltitude(ac, do.Altitude)
		if do.CancelSpeed {
			ac.Nav.CancelAssignedSpeed(s.State.SimTime.NavTime())
		}
	}

	switch do.Course {
	case courseClearOfAirspace:
		if s.holdOnCourse(ac, *oc) {
			return true
		}
		fallthrough
	case courseNow:
		if _, ok := ac.Nav.AssignedHeading(); ok {
			s.lg.Info("virtual controller turns on course", slog.String("adsb_callsign", string(ac.ADSBCallsign)))
		}
		ac.Nav.TurnOnCourse(string(ac.Exit), s.State.SimTime.NavTime())
	}
	return false
}

// ruleAltitude gives ac the altitude of a rule.
func (s *Sim) ruleAltitude(ac *Aircraft, alt RuleAltitude) {
	clearInterim := func() {
		if ac.FlightPlan != nil {
			ac.FlightPlan.clearInterimAltitudes()
		}
	}
	switch alt {
	case "":
	case altitudeCruise:
		if ac.Nav.RouteAltitudeActions || ac.Altitude() >= float32(ac.CruiseAltitude) {
			return
		}
		s.lg.Info("virtual controller climbs to cruise", slog.String("adsb_callsign", string(ac.ADSBCallsign)),
			slog.Int("final_altitude", ac.CruiseAltitude))
		clearInterim()
		ac.Nav.ClimbToCruise(float32(ac.CruiseAltitude), ac.IsDeparture(), s.State.SimTime.NavTime())
	case altitudeLastRestrict:
		if to, ok := lastRestrictionBelow(ac); ok {
			s.lg.Info("virtual controller descends to last restriction",
				slog.String("adsb_callsign", string(ac.ADSBCallsign)), slog.Int("altitude", int(to)))
			clearInterim()
			ac.AssignAltitude(int(to), false, s.State.SimTime, 0)
		}
	default:
		if feet, ok := alt.feet(); ok {
			if target, _, _ := ac.Nav.TargetAltitude(); int(target) == feet {
				return
			}
			s.lg.Info("virtual controller assigns altitude", slog.String("adsb_callsign", string(ac.ADSBCallsign)),
				slog.Int("altitude", feet))
			clearInterim()
			ac.AssignAltitude(feet, false, s.State.SimTime, 0)
		}
	}
}

// lastRestrictionBelow returns the altitude of the last altitude
// restriction on ac's route when it is below both the aircraft and the
// altitude it is flying to.
func lastRestrictionBelow(ac *Aircraft) (float32, bool) {
	var restriction *av.AltitudeRestriction
	for i := range ac.Nav.Waypoints {
		if r := ac.Nav.Waypoints[i].AltitudeRestriction(); r != nil {
			restriction = r
		}
	}
	if restriction == nil {
		return 0, false
	}
	alt := restriction.TargetAltitude(ac.Altitude())
	if target, _, _ := ac.Nav.TargetAltitude(); alt >= target || alt > ac.Altitude()-100 {
		return 0, false
	}
	return alt, true
}

// maxOnCourseHold bounds how long a virtual controller leaves an aircraft
// on the heading a human gave it, should the heading keep it in the human's
// airspace.
const maxOnCourseHold = 10 * time.Minute

// holdOnCourse reports whether the virtual controller should leave ac on
// the heading the human controller who handed it off gave it: a controller
// may climb an aircraft it was handed into its own airspace but not turn it
// until it is out of the airspace of the controller who had it.
func (s *Sim) holdOnCourse(ac *Aircraft, oc FutureOnCourse) bool {
	if oc.From == "" || s.State.SimTime.Sub(oc.Time) > maxOnCourseHold {
		return false
	}
	if _, ok := ac.Nav.AssignedHeading(); !ok {
		return false
	}
	return s.inAirspaceOf(ac, oc.From)
}

// Margins of a controller's airspace for inAirspaceOf: an aircraft is out of
// it 2.5 NM past its lateral boundary, or 1,000 feet past its top or floor
// (out of a block topped at FL230 at FL240).
const (
	airspaceLateralMarginNM = 2.5
	airspaceVerticalMargin  = 1000
)

// inAirspaceOf reports whether ac is within the airspace of the controller
// working pos (with every position combined with it), from the scenario's
// "airspace" volumes. A position with no volumes has no airspace to leave.
func (s *Sim) inAirspaceOf(ac *Aircraft, pos ControlPosition) bool {
	positions := s.State.GetPositionsForTCW(s.State.TCWForPosition(pos))
	if !slices.Contains(positions, pos) {
		positions = append(positions, pos)
	}
	alt := ac.Altitude()
	nmPerLongitude := ac.NmPerLongitude()
	p := math.LL2NM(ac.Position(), nmPerLongitude)
	for _, pos := range positions {
		for _, vols := range util.SortedMap(s.State.Airspace[pos]) {
			for _, vol := range vols {
				if alt <= float32(vol.LowerLimit-airspaceVerticalMargin) ||
					alt >= float32(vol.UpperLimit+airspaceVerticalMargin) {
					continue
				}
				if vol.ContainsPoint(ac.Position()) {
					return true
				}
				for _, ring := range vol.Boundaries {
					for i := range ring {
						a := math.LL2NM(ring[i].Point2LL, nmPerLongitude)
						b := math.LL2NM(ring[(i+1)%len(ring)].Point2LL, nmPerLongitude)
						if math.PointSegmentDistance(p, a, b) < airspaceLateralMarginNM {
							return true
						}
					}
				}
			}
		}
	}
	return false
}
