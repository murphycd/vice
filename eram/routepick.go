// eram/routepick.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"fmt"
	"strings"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/util"
)

// How far a trackball pick in a QU reroute may be from a fix or an airport to
// stand for it. ERAM's tolerances are adapted; these are vice's.
const (
	routePickFixNM     = 2
	routePickAirportNM = 2
)

// routePickFix returns what a trackball pick at p before the last point of a
// QU reroute stands for: the closest fix within routePickFixNM, or else the
// closest airport within routePickAirportNM, or else p's latitude and
// longitude.
func routePickFix(ctx *scope.Context, p math.Point2LL) string {
	var best string
	var bestNM float32
	consider := func(name string, loc math.Point2LL) {
		if math.Abs(loc[1]-p[1])*60 > bestNM {
			return // too far north or south; saves the distance
		}
		if d := math.NMDistance2LL(p, loc); d <= bestNM {
			best, bestNM = name, d
		}
	}
	// The server finds the name with Locate, which takes the scenario's
	// fixes and airports first, so a name that one of them shares with a
	// fix elsewhere stands for the scenario's.
	locates := func(tolNM float32) bool {
		loc, ok := ctx.Client.State.Locate(best)
		return ok && math.NMDistance2LL(p, loc) <= tolNM
	}

	bestNM = routePickFixNM
	for name, loc := range ctx.Client.State.Fixes {
		if !strings.HasPrefix(name, "_") { // the scenario's own points aren't fixes
			consider(name, loc)
		}
	}
	for name, n := range db.DB.Navaids {
		consider(name, n.Location)
	}
	for name, f := range db.DB.Fixes {
		consider(name, f.Location)
	}
	if best != "" && locates(routePickFixNM) {
		return best
	}

	best, bestNM = "", routePickAirportNM
	for icao, ap := range ctx.Client.State.Airports {
		consider(string(icao), ap.Location)
	}
	for icao, ap := range db.DB.Airports {
		consider(string(icao), ap.Location)
	}
	if best != "" && locates(routePickAirportNM) {
		return best
	}

	return latLongDM(p)
}

// latLongDM returns p in degrees and minutes as ERAM takes it, such as
// 4030N/07345W.
func latLongDM(p math.Point2LL) string {
	dm := func(v float32) (int, int) {
		m := int(math.Round(math.Abs(v) * 60))
		return m / 60, m % 60
	}
	latDeg, latMin := dm(p[1])
	longDeg, longMin := dm(p[0])
	return fmt.Sprintf("%02d%02d%s/%03d%02d%s", latDeg, latMin, util.Select(p[1] < 0, "S", "N"),
		longDeg, longMin, util.Select(p[0] < 0, "W", "E"))
}
