// aviation/overflight_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"testing"

	"github.com/mmp/vice/util"
)

// A route made only of airway names leaves takeAirways with nothing to fold
// them onto, so finalizing has to report that and stop rather than index into
// the empty result.
func TestOverflightAllAirwayRouteReportsRatherThanPanics(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: map[string][]Airway{"J80": nil, "J81": nil}}
	t.Cleanup(func() { testDB = oldDB })

	for _, route := range []string{"J80", "J80 J81"} {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Errorf("%s: %v", route, err)
			continue
		}

		of := Overflight{Waypoints: wps}
		var e util.ErrorLogger
		of.Finalize(testLocator{}, 60, 0, nil, nil, func(string) bool { return true }, &e)

		if !e.HaveErrors() {
			t.Errorf("%s: expected an error, got none", route)
		}
	}
}

// A "flight_strip_route" is a route as filed, so a word with a slash in it is
// a waypoint with actions written in the wrong place.
func TestCheckFlightStripRoute(t *testing.T) {
	for _, tc := range []struct {
		route string
		bad   bool
	}{
		{"", false},
		{"NEWEL J60 PSB WWSHR FOREY3", false},
		{"/. PSB291138 FOREY FOREY3", false},
		{"WWSHR NACCA/ho FOREY", true},
	} {
		var e util.ErrorLogger
		checkFlightStripRoute(tc.route, &e)
		if e.HaveErrors() != tc.bad {
			t.Errorf("%q: errors %q, want any: %v", tc.route, e.String(), tc.bad)
		}
	}
}
