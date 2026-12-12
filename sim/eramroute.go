// sim/eramroute.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/util"
)

// ERAMRoute is the route ERAM has stored for a flight: the aircraft's route
// when it appeared, as QU has amended it, and as a pilot's direct to a fix on
// it or reroute onto a STAR has when the scope enters the pilot's instructions
// in ERAM too (ERAMRouteDirect, ERAMReroute). Vectors and other directs leave
// it alone.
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
