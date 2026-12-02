// sim/neighborhandoff.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	gomath "math"
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// This file implements handoffs to a neighboring facility as a whole. An
// ERAM controller enters only the neighbor's letter or STARS id, D or DDD
// for Detroit TRACON, and the host picks the neighbor's position that
// receives the handoff from the neighbor's airspace, which the ARTCC adapts
// in neighbor_handoffs.

// NeighborHandoff is a neighbor's airspace for handoffs to it as a whole.
// Each stratum of an area is a fixed airspace volume that one of the
// neighbor's positions owns. A flight with one of Fixes in its route goes
// to the controller of the first of them listed whose altitude band, if it
// has one, holds the flight's altitude. Otherwise it goes to the
// owner of the volume that its path enters: the area where its path from
// its present position first goes into the neighbor, along its route and
// on past its end unless it lands there or, if it is on a heading, along
// the heading, and in it the stratum of its altitude. A flight already in an area is in that one,
// and one whose path enters none gets the area nearest to it, so that the
// handoff always goes to someone.
type NeighborHandoff struct {
	// AltitudeKind is the altitude compared with the strata: Assigned, the
	// hard altitude, which is the default, or Interim, the interim altitude
	// when there is one and the hard altitude otherwise. The hard altitude
	// is the assigned altitude, or for an arrival descending via a STAR the
	// one the data block shows. A block altitude counts as its upper limit,
	// and a flight with no altitude is compared by its requested altitude.
	AltitudeKind string                `json:"altitude_kind,omitempty"`
	Fixes        []NeighborHandoffFix  `json:"fixes,omitempty"`
	Areas        []NeighborHandoffArea `json:"areas"`
}

// NeighborHandoffFix sends a flight with the fix in its route to the
// controller. With an Altitude band, in hundreds of feet with both ends
// included, it sends only a flight whose altitude is in the band; the
// altitude is the one the strata are compared with. A zero band means any
// altitude.
type NeighborHandoffFix struct {
	Fix                 string `json:"fix"`
	Altitude            [2]int `json:"altitude,omitzero"`
	ReceivingController TCP    `json:"receiving_controller"`
}

// hasBand reports whether the rule is limited to an altitude band.
func (f NeighborHandoffFix) hasBand() bool {
	return f.Altitude != [2]int{}
}

// holds reports whether the rule sends a flight at alt, in hundreds of
// feet.
func (f NeighborHandoffFix) holds(alt int) bool {
	return !f.hasBand() || (f.Altitude[0] <= alt && alt <= f.Altitude[1])
}

// NeighborHandoffArea is a part of a neighbor's airspace, divided into
// strata.
type NeighborHandoffArea struct {
	Name     string                   `json:"name"`
	Boundary []av.ScenarioPoint2LL    `json:"boundary"`
	Strata   []NeighborHandoffStratum `json:"strata"`
}

// NeighborHandoffStratum is an altitude band of an area, in hundreds of
// feet with both ends included, and the controller that owns it.
type NeighborHandoffStratum struct {
	Altitude            [2]int `json:"altitude"`
	ReceivingController TCP    `json:"receiving_controller"`
}

const (
	NeighborHandoffAssignedAltitude = "Assigned"
	NeighborHandoffInterimAltitude  = "Interim"
)

// neighborHandoffHeadingReach is how far in nm a flight on a heading is
// followed to find where it enters the neighbor.
const neighborHandoffHeadingReach = 500

// neighborHandoffLandingRadius is how near its destination in nm a route
// ends that the flight lands at rather than carries on past.
const neighborHandoffLandingRadius = 5

// validateNeighborHandoffs checks the facility's neighbor_handoffs as far as
// it can without locations or the neighbors' positions.
func (fc *FacilityConfig) validateNeighborHandoffs(e *util.ErrorLogger) {
	for _, id := range util.SortedMapKeys(fc.FacilityAdaptation.NeighborHandoffs) {
		e.Push(fmt.Sprintf("neighbor_handoffs[%s]", id))
		if !slices.ContainsFunc(fc.HandoffIDs, func(hid HandoffID) bool { return hid.ID == id }) {
			e.ErrorString(`%q is not in "handoff_ids"`, id)
		}
		if nh := fc.FacilityAdaptation.NeighborHandoffs[id]; nh == nil {
			e.ErrorString("no adaptation given")
		} else {
			nh.validate(e)
		}
		e.Pop()
	}
}

func (nh *NeighborHandoff) validate(e *util.ErrorLogger) {
	if nh.AltitudeKind != "" && nh.AltitudeKind != NeighborHandoffAssignedAltitude &&
		nh.AltitudeKind != NeighborHandoffInterimAltitude {
		e.ErrorString(`"altitude_kind" must be %q or %q, not %q`, NeighborHandoffAssignedAltitude,
			NeighborHandoffInterimAltitude, nh.AltitudeKind)
	}
	for i, f := range nh.Fixes {
		if !av.IsNamedFix(f.Fix) || strings.ToUpper(f.Fix) != f.Fix {
			e.ErrorString(`fixes[%d]: "fix" must be the name of a fix in capitals, not %q`, i, f.Fix)
		} else if slices.ContainsFunc(nh.Fixes[:i], func(g NeighborHandoffFix) bool {
			return g.Fix == f.Fix && (!g.hasBand() || !f.hasBand() ||
				(f.Altitude[0] <= g.Altitude[1] && g.Altitude[0] <= f.Altitude[1]))
		}) {
			e.ErrorString(`fixes[%d]: %q is given more than once for the same altitudes`, i, f.Fix)
		}
		if f.hasBand() {
			if f.Altitude[0] < 0 {
				e.ErrorString(`fixes[%d]: "altitude" %d is below 0`, i, f.Altitude[0])
			}
			if f.Altitude[0] > f.Altitude[1] {
				e.ErrorString(`fixes[%d]: lower end of "altitude" %d above upper end %d`, i,
					f.Altitude[0], f.Altitude[1])
			}
		}
		if f.ReceivingController == "" {
			e.ErrorString(`fixes[%d]: must provide "receiving_controller"`, i)
		}
	}
	if len(nh.Areas) == 0 {
		e.ErrorString(`must provide "areas"`)
	}
	for i, area := range nh.Areas {
		e.Push(fmt.Sprintf("areas[%d] %s", i, area.Name))
		if len(area.Boundary) < 3 {
			e.ErrorString(`must provide at least 3 points in "boundary"`)
		}
		if len(area.Strata) == 0 {
			e.ErrorString(`must provide "strata"`)
		}
		for j, st := range area.Strata {
			if st.ReceivingController == "" {
				e.ErrorString(`strata[%d]: must provide "receiving_controller"`, j)
			}
			if st.Altitude[0] < 0 {
				e.ErrorString(`strata[%d]: "altitude" %d is below 0`, j, st.Altitude[0])
			}
			if st.Altitude[0] > st.Altitude[1] {
				e.ErrorString(`strata[%d]: lower end of "altitude" %d above upper end %d`, j,
					st.Altitude[0], st.Altitude[1])
			}
			for k, other := range area.Strata[:j] {
				if st.Altitude[0] <= other.Altitude[1] && other.Altitude[0] <= st.Altitude[1] {
					e.ErrorString(`strata[%d]: "altitude" overlaps strata[%d]`, j, k)
				}
			}
		}
		e.Pop()
	}
}

// finalize locates the boundaries and checks that the fixes are known.
func (nh *NeighborHandoff) finalize(loc av.Locator, e *util.ErrorLogger) {
	for i, f := range nh.Fixes {
		if _, ok := loc.Locate(f.Fix); !ok {
			e.ErrorString(`fixes[%d]: unknown fix %q%s`, i, f.Fix, av.SuggestFixes(loc, f.Fix, math.Point2LL{}))
		}
	}
	for i := range nh.Areas {
		area := &nh.Areas[i]
		for j := range area.Boundary {
			area.Boundary[j].Resolve(loc, fmt.Sprintf("areas[%d] %s boundary", i, area.Name), e)
		}
	}
}

// HandoffTrackToNeighbor hands the track to the neighbor whose handoff id
// is neighbor, at the position its neighbor_handoffs pick for the flight.
func (s *Sim) HandoffTrackToNeighbor(tcw TCW, acid ACID, neighbor string) error {
	var toTCP TCP
	if err := s.dispatchTrackedFlightPlanCommand(tcw, acid,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) error {
			nh := s.State.FacilityAdaptation.NeighborHandoffs[neighbor]
			if nh == nil {
				return av.ErrNoController
			} else if ac == nil {
				return av.ErrNoAircraftForCallsign
			}
			var how string
			toTCP, how = nh.receivingController(fp, ac)
			if s.lg != nil {
				s.lg.Infof("neighbor handoff: %s to %s by %s: %s", fp.ACID, neighbor, how, toTCP)
			}
			return s.checkHandoff(tcw, fp, ac, toTCP)
		},
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) {
			s.handoffTrack(fp, toTCP)
		}); err != nil {
		return err
	}
	s.publish()
	return nil
}

// receivingController returns the controller the adaptation picks for the
// flight and how it was picked, for the log.
func (nh *NeighborHandoff) receivingController(fp *FlightPlan, ac *Aircraft) (TCP, string) {
	route := flightRouteFixes(fp, ac)
	alt := nh.altitude(fp)
	for _, f := range nh.Fixes {
		if slices.Contains(route, f.Fix) && f.holds(alt) {
			return f.ReceivingController, "fix " + f.Fix
		}
	}

	area := &nh.Areas[nh.entryArea(ac)]
	st := slices.MinFunc(area.Strata, func(a, b NeighborHandoffStratum) int {
		return a.distance(alt) - b.distance(alt)
	})
	return st.ReceivingController, fmt.Sprintf("area %s at %d", area.Name, alt)
}

// flightRouteFixes returns the fixes of the flight's filed route and of the
// route the aircraft is cleared on, including one it hasn't started flying
// yet.
func flightRouteFixes(fp *FlightPlan, ac *Aircraft) []string {
	route := strings.FieldsFunc(fp.Route, func(r rune) bool { return r == ' ' || r == '.' })
	if ac != nil {
		for _, wp := range ac.Nav.AssignedWaypoints() {
			route = append(route, wp.Fix)
		}
	}
	return route
}

// altitude returns the flight's altitude for the strata in hundreds of
// feet.
func (nh *NeighborHandoff) altitude(fp *FlightPlan) int {
	alt := fp.AssignedAltitude
	if fp.HasAltitudeBlock() {
		alt = fp.AltitudeBlock[1]
	} else if alt == 0 {
		alt = fp.PerceivedAssigned
	}
	if nh.AltitudeKind == NeighborHandoffInterimAltitude {
		if interim, _ := fp.DisplayedInterimAltitude(); interim > 0 {
			alt = interim
		}
	}
	if alt == 0 {
		alt = fp.RequestedAltitude
	}
	return alt / 100
}

// distance returns how far alt is outside the stratum, 0 if inside.
func (st NeighborHandoffStratum) distance(alt int) int {
	return max(st.Altitude[0]-alt, alt-st.Altitude[1], 0)
}

// entryArea returns the index of the area the aircraft enters the neighbor
// in; see NeighborHandoff.
func (nh *NeighborHandoff) entryArea(ac *Aircraft) int {
	polys := make([][]math.Point2LL, len(nh.Areas))
	for i, area := range nh.Areas {
		for _, p := range area.Boundary {
			polys[i] = append(polys[i], p.Point2LL)
		}
	}

	pos := ac.Position()
	ahead := func(from math.Point2LL, hdg math.TrueHeading) math.Point2LL {
		return math.Offset2LL(from, hdg, neighborHandoffHeadingReach)
	}
	path := []math.Point2LL{pos}
	if hdg, ok := ac.Nav.AssignedHeading(); ok {
		path = append(path, ahead(pos, math.MagneticToTrue(hdg, ac.MagneticVariation())))
	} else {
		for _, wp := range ac.Nav.AssignedWaypoints() {
			if !wp.Location.IsZero() {
				path = append(path, wp.Location)
			}
		}
		n := len(path)
		dest := ac.ArrivalAirportLocation()
		switch {
		case n > 1 && !dest.IsZero() && math.NMDistance2LL(path[n-1], dest) < neighborHandoffLandingRadius:
			// Its route ends where it lands.
		case n > 1 && math.NMDistance2LL(path[n-2], path[n-1]) > 0.1:
			// Past the end of its route it carries on the same way.
			path = append(path, ahead(path[n-1], math.Heading2LL(path[n-2], path[n-1])))
		default:
			// No route ahead: carry on as it is going.
			path = append(path, ahead(path[n-1], math.MagneticToTrue(ac.Heading(), ac.MagneticVariation())))
		}
	}
	if i := math.FirstPolygonEntered(path, polys); i != -1 {
		return i
	}

	// The path enters none: the area nearest the aircraft.
	nmPerLongitude := ac.NmPerLongitude()
	p := math.LL2NM(pos, nmPerLongitude)
	nearest, nearestDist := 0, float32(gomath.MaxFloat32)
	for i, poly := range polys {
		for k := range poly {
			v, w := math.LL2NM(poly[k], nmPerLongitude), math.LL2NM(poly[(k+1)%len(poly)], nmPerLongitude)
			if d := math.PointSegmentDistance(p, v, w); d < nearestDist {
				nearest, nearestDist = i, d
			}
		}
	}
	return nearest
}
