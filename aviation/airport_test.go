// aviation/airport_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"slices"
	"strings"
	"testing"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// A route's final STAR has to be one the CIFP charts at the airport or, in a
// historical scenario, one of the scenario's arrivals flies, matched by its
// base name either way.
func TestTrafficRouteSTARs(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airports: map[ICAOAirportCode]testAirport{
		"KTST": {Id: "KTST", Location: math.Point2LL{-93, 45}, Runways: []Runway{{Id: "12"}},
			STARs: map[string]STAR{"CURRENT1": {}}},
		"KORD": {Id: "KORD"},
	}}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		route      string
		historical []string
		ok         bool
	}{
		{"SHONN CURRENT2", nil, true},
		{"SHONN RETIRED3", nil, false},
		{"SHONN RETIRED3", []string{"RETIRED3"}, true},
		{"SHONN RETIRED2", []string{"RETIRED3"}, true},
		{"SHONN RETIERD3", []string{"RETIRED3"}, false},
		{"SHONN CURRENT1", []string{"RETIRED3"}, true},
	} {
		ap := &Airport{TrafficRoutes: TrafficRoutes{Arrivals: map[ICAOAirportCode]TrafficRouteSet{
			"KORD": {{Route: tc.route}}}}}
		var e util.ErrorLogger
		ap.Finalize("KTST", testLocator{"SHONN": {-94, 45}}, 45, 0, nil, nil, nil,
			func(string) bool { return true }, tc.historical, &e)
		if ok := !strings.Contains(e.String(), "matches no STAR"); ok != tc.ok {
			t.Errorf("%q with historical STARs %v: accepted %v, expected %v: %s", tc.route,
				tc.historical, ok, tc.ok, e.String())
		}
	}
}

func TestNegativeVFRRates(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airports: map[ICAOAirportCode]testAirport{
		"KTST": {Id: "KTST", Location: math.Point2LL{-93, 45}, Runways: []Runway{{Id: "12"}}},
	}}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		random, route float32
		ok            bool
	}{
		{5, 2, true},
		{-5, 20, false},
		{5, -2, false},
	} {
		ap := &Airport{}
		ap.VFR.Randoms.Rate = tc.random
		ap.VFR.Routes = []VFRRouteSpec{{Name: "shoreline", Rate: tc.route, Destination: "KTST"}}
		var e util.ErrorLogger
		ap.Finalize("KTST", testLocator{}, 45, 0, nil, nil, nil, func(string) bool { return true }, nil, &e)
		if ok := !strings.Contains(e.String(), "negative"); ok != tc.ok {
			t.Errorf("rates %.0f and %.0f: accepted %v, expected %v: %s", tc.random, tc.route, ok, tc.ok, e.String())
		}
	}
}

// An airport's "vfr" "beacon_codes" takes single codes and ranges in octal
// and refuses anything else, special purpose codes included.
func TestVFRBeaconCodes(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airports: map[ICAOAirportCode]testAirport{
		"KTST": {Id: "KTST", Location: math.Point2LL{-81, 43}, Runways: []Runway{{Id: "09"}}},
	}}
	t.Cleanup(func() { testDB = oldDB })

	var e util.ErrorLogger
	util.CheckJSON[Airport]([]byte(`{"vfr": {"beacon_codes": ["5301-5377", "5501"]}}`), &e)
	if e.HaveErrors() {
		t.Fatalf("beacon_codes not accepted: %s", e.String())
	}

	for _, tc := range []struct {
		codes []string
		want  [][2]Squawk
		err   string
	}{
		{codes: nil, want: nil},
		{codes: []string{"5301-5377", "5501"}, want: [][2]Squawk{{0o5301, 0o5377}, {0o5501, 0o5501}}},
		{codes: []string{"5381"}, err: `Invalid squawk code "5381"`},
		{codes: []string{"530"}, err: `Invalid squawk code "530"`},
		{codes: []string{"5377-5301"}, err: "is greater than second"},
		{codes: []string{"7700"}, err: "7700 is a special purpose code"},
		{codes: []string{"7701-7777"}, err: "7777 is a special purpose code"},
	} {
		var ap Airport
		ap.VFR.BeaconCodes = tc.codes
		var e util.ErrorLogger
		ap.Finalize("KTST", testLocator{}, 45, 0, nil, nil, nil, func(string) bool { return true }, nil, &e)
		if tc.err == "" {
			if e.HaveErrors() {
				t.Errorf("%v: unexpected errors: %s", tc.codes, e.String())
			}
			if got := ap.VFRBeaconCodes(); !slices.Equal(got, tc.want) {
				t.Errorf("%v: got ranges %v, want %v", tc.codes, got, tc.want)
			}
		} else if !strings.Contains(e.String(), `"beacon_codes"`) || !strings.Contains(e.String(), tc.err) {
			t.Errorf("%v: got errors %q, want one under \"beacon_codes\" with %q", tc.codes, e.String(), tc.err)
		}
	}
}
