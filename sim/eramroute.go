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
	// Next is the index in Waypoints of the first point the aircraft hasn't
	// passed, or of the last point once it has passed it: the route keeps its
	// destination.
	Next int
}

// makeERAMRoute returns a stored route of the points of wps that have a
// location.
func makeERAMRoute(wps []av.Waypoint) ERAMRoute {
	return ERAMRoute{Waypoints: util.FilterSlice(wps, func(wp av.Waypoint) bool { return !wp.Location.IsZero() })}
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

// How near a point of ERAM's route ahead a QU reroute's last point, given by
// its location, must be to tie in there, or else how near a leg ahead to tie
// in after it. ERAM's distances are adapted; these are vice's.
const (
	routeMergePointNM = 2
	routeMergeLegNM   = 2
)

// pointNear returns the index in Waypoints of the point ahead closest to p
// if it is within nm of p, or -1. The scenario's own points, named with a
// leading "_", don't count.
func (r ERAMRoute) pointNear(p math.Point2LL, nm float32) int {
	best := -1
	for i := r.Next; i < len(r.Waypoints); i++ {
		if strings.HasPrefix(r.Waypoints[i].Fix, "_") {
			continue
		}
		if d := math.NMDistance2LL(p, r.Waypoints[i].Location); d < nm {
			best, nm = i, d
		}
	}
	return best
}

// legNear returns the index in Waypoints of the end of the leg ahead
// closest to p if p is within nm of it, or -1. Of the leg the aircraft is on
// only the part ahead of pos counts: from pos, before the route's first
// point, and otherwise from abeam pos. A leg doesn't count for a p before
// its start.
func (r ERAMRoute) legNear(p, pos math.Point2LL, nm float32) int {
	best := -1
	for i := r.Next; i < len(r.Waypoints); i++ {
		start, end := pos, r.Waypoints[i].Location
		if i > 0 {
			start = r.Waypoints[i-1].Location
			if i == r.Next {
				start = math.Lerp2f(math.Clamp(alongLeg(pos, start, end), 0, 1), start, end)
			}
		}
		if alongLeg(p, start, end) < 0 {
			continue
		}
		if d := math.NMDistanceToSegment2LL(p, start, end); d < nm {
			best, nm = i, d
		}
	}
	return best
}

// alongLeg returns how far along the leg from a to b p is abeam, as a
// fraction of the leg: 0 at a, 1 at b, and less than 0 behind a.
func alongLeg(p, a, b math.Point2LL) float32 {
	nmPerLongitude := math.NMPerLongitudeAt(p)
	pNM, aNM, bNM := math.LL2NM(p, nmPerLongitude), math.LL2NM(a, nmPerLongitude), math.LL2NM(b, nmPerLongitude)
	leg := math.Sub2f(bNM, aNM)
	if math.Dot(leg, leg) == 0 {
		return 0
	}
	return math.Dot(math.Sub2f(pNM, aNM), leg) / math.Dot(leg, leg)
}

// passed moves the route on past fix, which the aircraft has flown over,
// along with any points before it the aircraft was sent direct past. The
// last point stays, as the pilot's route keeps its destination.
func (r *ERAMRoute) passed(fix string) {
	if i := r.indexAhead(fix); i != -1 {
		r.Next = min(i+1, len(r.Waypoints)-1)
	}
}

// amend replaces the route's points before the one at index i with wps.
func (r *ERAMRoute) amend(wps []av.Waypoint, i int) {
	r.Waypoints = slices.Concat(wps, r.Waypoints[i:])
	r.Next = 0
}
