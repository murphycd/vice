// sim/routeline.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"

	"github.com/mmp/vice/math"
)

// RouteLineStart is where ERAM starts a QU route line: a point on the
// flight plan route that ERAM moves along the route each update. While the
// track is a flight plan aided track (FLAT) the point is abeam the target.
// Otherwise ERAM cannot rely on the track's ground speed, so it moves the
// point on at the filed true airspeed with the winds aloft. It does not
// follow a vector off the route. It stays on the route and passes the
// route's points on its own, so a point the aircraft was vectored around
// counts as passed.
type RouteLineStart struct {
	Pos   math.Point2LL   // on the route
	From  math.Point2LL   // where the leg Pos is on starts
	Ahead []math.Point2LL // the route's points after Pos
}

// routeLineFlatNM is how close to the route a target must be for its track
// to be taken as FLAT. Vice has no track modes; a controller believes 5nm
// decides between a FLAT and a free track. Any other track, free or coast,
// is not FLAT.
const routeLineFlatNM = 5

// routePoints returns the locations of the aircraft's route, the one it has
// been cleared on even if the pilot has not reacted to it yet.
func routePoints(ac *Aircraft) []math.Point2LL {
	var pts []math.Point2LL
	for _, wp := range ac.Nav.AssignedWaypoints() {
		if !wp.Location.IsZero() {
			pts = append(pts, wp.Location)
		}
	}
	return pts
}

// resetRouteLineStart starts the route line at the target again, as after a
// route amendment, which in ERAM begins at the aircraft's present position.
func (ac *Aircraft) resetRouteLineStart() {
	ac.RouteLine = RouteLineStart{}
}

// updateRouteLineStart moves the start of the aircraft's route line on by
// the given hours of flight.
func (s *Sim) updateRouteLineStart(ac *Aircraft, hours float32) {
	route := routePoints(ac)
	rl := &ac.RouteLine
	pos := ac.Nav.FlightState.Position

	isSuffix := func(s, of []math.Point2LL) bool {
		return len(s) <= len(of) && slices.Equal(s, of[len(of)-len(s):])
	}
	switch {
	case len(route) == 0:
		*rl = RouteLineStart{}
		return
	case len(rl.Ahead) > 0 && isSuffix(rl.Ahead, route):
		// The line's start has passed points the aircraft has not, as when
		// it is vectored, or both are at the same point of the route.
	case len(rl.Ahead) > 0 && isSuffix(route, rl.Ahead):
		// The aircraft has passed points the line's start has not yet, or
		// was sent direct to a point further on without an amendment,
		// which ERAM does not know of. ERAM keeps to the route it has.
	default:
		*rl = RouteLineStart{Pos: pos, From: pos, Ahead: route}
		return
	}

	nmPerLongitude := math.NMPerLongitudeAt(pos)
	toNM := func(p math.Point2LL) [2]float32 { return math.LL2NM(p, nmPerLongitude) }

	// A FLAT track: the start goes abeam the target, on this leg or the
	// next one if the target is closer to that.
	target := toNM(pos)
	from := rl.From
	best, bestDist, bestT := -1, float32(routeLineFlatNM), float32(0)
	for i := 0; i < min(2, len(rl.Ahead)); i++ {
		a, b := toNM(from), toNM(rl.Ahead[i])
		if d := math.PointSegmentDistance(target, a, b); d <= bestDist {
			ab := math.Sub2f(b, a)
			best, bestDist, bestT = i, d, 0
			if l2 := math.Dot(ab, ab); l2 > 0 {
				bestT = math.Clamp(math.Dot(math.Sub2f(target, a), ab)/l2, 0, 1)
			}
		}
		from = rl.Ahead[i]
	}
	if best != -1 {
		if best == 1 {
			rl.From, rl.Ahead = rl.Ahead[0], rl.Ahead[1:]
		}
		if bestT == 1 {
			// Abeam the end of the leg: past its point
			rl.Pos, rl.From, rl.Ahead = rl.Ahead[0], rl.Ahead[0], rl.Ahead[1:]
		} else {
			rl.Pos = math.NM2LL(math.Lerp2f(bestT, toNM(rl.From), toNM(rl.Ahead[0])), nmPerLongitude)
		}
		return
	}

	// Any other track: the start moves on along the route at the filed
	// true airspeed with the winds aloft where it is, passing the route's
	// points as it reaches them.
	gs := s.filedGroundSpeed(ac)
	for hours > 0 && len(rl.Ahead) > 0 {
		next := rl.Ahead[0]
		course := math.Heading2LL(rl.Pos, next)
		speed := gs(rl.Pos, course)
		d := math.NMDistance2LL(rl.Pos, next)
		if d > speed*hours {
			rl.Pos = math.Offset2LL(rl.Pos, course, speed*hours)
			return
		}
		hours -= d / speed
		rl.Pos, rl.From, rl.Ahead = next, next, rl.Ahead[1:]
	}
}

// routeLineStartNext returns where the QU route line starts now and the
// first route point after that, for the scope to move the start of a line
// it shows. It is zero if the route is empty.
func (ac *Aircraft) routeLineStartNext() (start, next math.Point2LL) {
	if rl := ac.RouteLine; len(rl.Ahead) > 0 {
		return rl.Pos, rl.Ahead[0]
	}
	for _, wp := range ac.Nav.AssignedWaypoints() {
		if !wp.Location.IsZero() {
			return ac.Nav.FlightState.Position, wp.Location
		}
	}
	return ac.Nav.FlightState.Position, math.Point2LL{}
}

// routeLineRoute returns where the QU route line starts and the route
// points it runs through after that.
func (ac *Aircraft) routeLineRoute() (math.Point2LL, []math.Point2LL) {
	if rl := ac.RouteLine; len(rl.Ahead) > 0 {
		return rl.Pos, rl.Ahead
	}
	return ac.Nav.FlightState.Position, routePoints(ac)
}
