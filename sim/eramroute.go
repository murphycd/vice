// sim/eramroute.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// ERAMRoute is the route ERAM has stored for a flight: the aircraft's route
// when it appeared, as QU has amended it, and as a pilot's direct to a fix on
// it has when the scope enters the pilot's instructions in ERAM too
// (ERAMRouteDirect). Vectors and other directs leave it alone.
type ERAMRoute struct {
	Waypoints []av.Waypoint
	// Start is where the target was when the route was stored or amended:
	// where its first leg starts.
	Start math.Point2LL
	// Pos is where ERAM has the aircraft on the route, where QU lines start:
	// abeam the target for a FLAT track. ERAM can't trust a free track's
	// ground speed, so its Pos moves on along the route at filed TAS + winds.
	Pos math.Point2LL
	// Next is the index in Waypoints of the first point after Pos, or of the
	// last point once Pos has reached it: the route keeps its destination.
	Next int
	// Free is whether the track was not FLAT at the last update.
	Free bool
	// Rejoin is the index in Waypoints of the end of the leg before the one
	// the track was last FLAT on. The target may be back on the route on any
	// leg from there, even behind Pos: after vectors, or on the leg into a fix
	// it holds at.
	Rejoin int
}

// freeTrack reports whether ERAM tracks the aircraft free rather than FLAT: its
// flight plan has no route to track it along, or it is off the route.
func (ac *Aircraft) freeTrack() bool {
	return ac.ERAMRoute.Free || (ac.FlightPlan != nil && strings.TrimSpace(ac.FlightPlan.Route) == "")
}

// routeLineFlatNM is how close to its route a target counts as FLAT (Vice has no
// track modes). About 5nm on the real scope.
const routeLineFlatNM = 5

// makeERAMRoute returns a stored route of the points of wps that have a
// location, starting at pos.
func makeERAMRoute(wps []av.Waypoint, pos math.Point2LL) ERAMRoute {
	return ERAMRoute{
		Waypoints: util.FilterSlice(wps, func(wp av.Waypoint) bool { return !wp.Location.IsZero() }),
		Start:     pos,
		Pos:       pos,
	}
}

// Ahead returns the route's points from Next.
func (r ERAMRoute) Ahead() []av.Waypoint {
	return r.Waypoints[r.Next:]
}

// indexAhead returns the index in Waypoints of fix if it is at or after Next,
// or -1.
func (r ERAMRoute) indexAhead(fix string) int {
	if i := slices.IndexFunc(r.Ahead(), func(wp av.Waypoint) bool { return wp.Fix == fix }); i != -1 {
		return r.Next + i
	}
	return -1
}

// amend replaces the route's points before the one at index i with wps. ERAM
// restarts the amended route, and its route line, at pos, the aircraft's
// present position.
func (r *ERAMRoute) amend(wps []av.Waypoint, i int, pos math.Point2LL) {
	*r = ERAMRoute{Waypoints: slices.Concat(wps, r.Waypoints[i:]), Start: pos, Pos: pos}
}

// legStart returns where the leg into Waypoints[i] starts.
func (r ERAMRoute) legStart(i int) math.Point2LL {
	if i == 0 {
		return r.Start
	}
	return r.Waypoints[i-1].Location
}

// linePoints returns where the QU line starts and the route's points after it.
func (r ERAMRoute) linePoints() (math.Point2LL, []math.Point2LL) {
	return r.Pos, util.MapSlice(r.Ahead(), func(wp av.Waypoint) math.Point2LL { return wp.Location })
}

// updateERAMRoute moves the aircraft's position on ERAM's route abeam a FLAT
// track's target, or a free track's on along the route by hoursFlown.
func (s *Sim) updateERAMRoute(ac *Aircraft, hoursFlown float32) {
	r := &ac.ERAMRoute
	if len(r.Waypoints) == 0 {
		return
	}
	acPos := ac.Nav.FlightState.Position

	// Legs are measured in nm on a flat projection around the target.
	nmPerLongitude := math.NMPerLongitudeAt(acPos)
	toNM := func(p math.Point2LL) [2]float32 { return math.LL2NM(p, nmPerLongitude) }
	targetNM := toNM(acPos)
	// How far along the leg into Waypoints[i] (0 to 1) the point abeam the
	// target is, and the target's distance from it in nm
	abeam := func(i int) (frac, distNM float32) {
		startNM, endNM := toNM(r.legStart(i)), toNM(r.Waypoints[i].Location)
		leg := math.Sub2f(endNM, startNM)
		if lengthSq := math.Dot(leg, leg); lengthSq > 0 {
			frac = math.Clamp(math.Dot(math.Sub2f(targetNM, startNM), leg)/lengthSq, 0, 1)
		}
		return frac, math.Distance2f(targetNM, math.Lerp2f(frac, startNM, endNM))
	}

	// FLAT track: abeam the target on the nearer of this leg and the next, else on
	// the first leg further on within routeLineFlatNM. Ties keep the earlier leg,
	// for routes that double back.
	bestLeg, bestDistNM, bestFrac := -1, float32(routeLineFlatNM), float32(0)
	for i := r.Next; i < len(r.Waypoints) && (i < r.Next+2 || bestLeg == -1); i++ {
		if frac, distNM := abeam(i); distNM < bestDistNM {
			bestLeg, bestDistNM, bestFrac = i, distNM, frac
		}
	}
	if bestLeg == -1 || (bestLeg == r.Next && bestFrac <= 0) {
		// The aircraft may be back on the route behind Pos
		for i := r.Rejoin; i < len(r.Waypoints); i++ {
			if frac, distNM := abeam(i); distNM < bestDistNM {
				bestLeg, bestDistNM, bestFrac = i, distNM, frac
			}
		}
	}
	if bestLeg != -1 {
		r.Free = false
		r.Next = bestLeg
		if bestFrac >= 1 && r.Next < len(r.Waypoints)-1 {
			// Abeam the end of the leg, so past its point
			r.Pos = r.Waypoints[r.Next].Location
			r.Next++
		} else {
			r.Pos = math.NM2LL(math.Lerp2f(bestFrac, toNM(r.legStart(r.Next)), toNM(r.Waypoints[r.Next].Location)),
				nmPerLongitude)
		}
		r.Rejoin = max(r.Next-1, 0)
		return
	}

	// Free track: move on along the route at filed TAS + winds, stopping at the route's end
	r.Free = true
	groundSpeed := s.filedGroundSpeed(ac)
	for hoursFlown > 0 {
		next := r.Waypoints[r.Next].Location
		course := math.Heading2LL(r.Pos, next)
		speed := groundSpeed(r.Pos, course)
		distNM := math.NMDistance2LL(r.Pos, next)
		if distNM > speed*hoursFlown {
			r.Pos = math.Offset2LL(r.Pos, course, speed*hoursFlown)
			return
		}
		hoursFlown -= distNM / speed
		r.Pos = next
		if r.Next == len(r.Waypoints)-1 {
			return
		}
		r.Next++
	}
}
