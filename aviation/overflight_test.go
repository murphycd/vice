// aviation/overflight_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"testing"

	"github.com/mmp/vice/util"
)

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
