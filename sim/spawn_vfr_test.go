// sim/spawn_vfr_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/wx"
)

// seedWeatherAirports adds KAAA at sea level and KBBB at 1,000', 20 nm east
// of it, to both the airport database and the sim, and KCCC, 5 nm from KBBB,
// to the database alone, so it has no METAR of its own.
func seedWeatherAirports(t *testing.T, s *Sim) {
	t.Helper()
	nm := func(x float32) math.Point2LL { return math.NM2LL([2]float32{x, 0}, testNmPerLongitude) }
	airports := []db.Airport{
		{Id: "KAAA", Location: nm(0), Elevation: 0},
		{Id: "KBBB", Location: nm(20), Elevation: 1000},
		{Id: "KCCC", Location: nm(25), Elevation: 500},
	}
	for _, ap := range airports {
		old, ok := db.DB.Airports[ap.Id]
		db.DB.Airports[ap.Id] = ap
		t.Cleanup(func() {
			if ok {
				db.DB.Airports[ap.Id] = old
			} else {
				delete(db.DB.Airports, ap.Id)
			}
		})
	}
	for _, ap := range airports[:2] {
		s.State.Airports[ap.Id] = &av.Airport{Location: ap.Location}
		s.State.Airports[ap.Id].VFR.Randoms.Rate = 10
		s.State.DepartureAirports[ap.Id] = nil
	}
}

func setTestMETAR(s *Sim, icao av.ICAOAirportCode, raw string) {
	setStationMETAR(s, icao, wx.METAR{ICAO: string(icao), Raw: string(icao) + " " + raw})
}

func TestVFRCloudTop(t *testing.T) {
	s := NewTestSim(testLogger())
	s.State.DepartureAirports = map[av.ICAOAirportCode]any{}
	seedWeatherAirports(t, s)

	setTestMETAR(s, "KAAA", "10SM FEW050")
	setTestMETAR(s, "KBBB", "10SM SCT040")
	if top := s.vfrCloudTop("KAAA", "KBBB"); top != maxVFRAltitude {
		t.Errorf("no ceilings: got %d, want %d", top, maxVFRAltitude)
	}

	setTestMETAR(s, "KAAA", "10SM BKN030")
	setTestMETAR(s, "KBBB", "10SM OVC025")
	if top := s.vfrCloudTop("KAAA", "KBBB"); top != 2500 {
		t.Errorf("lower ceiling at the departure airport: got %d, want 2500", top)
	}
	// KCCC reports nothing, so KBBB, the station nearest it, stands in.
	if top := s.vfrCloudTop("KBBB", "KCCC"); top != 3000 {
		t.Errorf("ceiling over the nearest station: got %d, want 3000", top)
	}
}

func TestVFRCruiseUnder(t *testing.T) {
	tests := []struct {
		name         string
		top, surface int
		course       math.MagneticHeading
		want         int
	}{
		{"eastbound, odd thousand plus 500", 7700, 0, 90, 7500},
		{"westbound, even thousand plus 500", 7700, 0, 270, 6500},
		{"westbound, already even", 4700, 1000, 270, 4500},
		{"3,000' above the surface takes any 500' step", 4400, 1000, 90, 4000},
		{"low clouds", 2900, 0, 90, 2500},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := vfrCruiseUnder(test.top, test.surface, test.course); got != test.want {
				t.Errorf("got %d, want %d", got, test.want)
			}
		})
	}
}

// No VFR flight departs or arrives at an airport that is IMC. One that is due
// waits out the weather, which doesn't count against the route-finding circuit
// breaker.
func TestVFRDeparturesAvoidIMC(t *testing.T) {
	s := NewTestSim(testLogger())
	s.State.DepartureAirports = map[av.ICAOAirportCode]any{}
	seedWeatherAirports(t, s)
	s.STARSComputer = makeSTARSComputer("TEST")
	due := s.State.SimTime.Add(-time.Minute)
	depState := &RunwayLaunchState{VFRSpawnRate: 10, NextVFRSpawn: due}
	s.DepartureState["KAAA"] = map[av.RunwayID]*RunwayLaunchState{"09": depState}

	setTestMETAR(s, "KAAA", "1SM BR OVC004")
	setTestMETAR(s, "KBBB", "10SM CLR")
	s.State.LaunchConfig.DepartureMode = LaunchAutomatic
	s.spawnVFRDepartures()
	if len(s.Aircraft) != 0 || depState.NextVFRSpawn != due {
		t.Errorf("got %d aircraft, next departure at %v; want none and the one that is due at %v left due",
			len(s.Aircraft), depState.NextVFRSpawn, due)
	}
	if depState.VFRAttempts != 0 {
		t.Errorf("IMC counted %d route attempts", depState.VFRAttempts)
	}

	if ap, _ := s.currentVFRTraffic().departing("KAAA"); ap.departures != 0 {
		t.Errorf("%.2f of the VFR flights depart an airport that is IMC", ap.departures)
	}
	kbbb, _ := s.currentVFRTraffic().departing("KBBB")
	for _, f := range kbbb.flights {
		if (f.rate > 0) != (f.arrive == "KBBB") {
			t.Errorf("%.2f flights an hour from KBBB to %s", f.rate, f.arrive)
		}
	}
}

// Each time that no route is found for a departure, the airport waits longer
// to try again, up to the time between its departures.
func TestVFRDepartureWithoutRoute(t *testing.T) {
	s := NewTestSim(testLogger())
	s.State.DepartureAirports = map[av.ICAOAirportCode]any{}
	// These have no runways, so there are no routes between them.
	seedWeatherAirports(t, s)
	s.STARSComputer = makeSTARSComputer("TEST")
	depState := &RunwayLaunchState{VFRSpawnRate: 10, NextVFRSpawn: s.State.SimTime.Add(-time.Second)}
	s.DepartureState["KAAA"] = map[av.RunwayID]*RunwayLaunchState{"09": depState}
	s.State.LaunchConfig.DepartureMode = LaunchAutomatic

	// At 10 an hour, departures are 5.1 to 6.9 minutes apart.
	for i, want := range [][2]time.Duration{
		{time.Minute, time.Minute},
		{2 * time.Minute, 2 * time.Minute},
		{4 * time.Minute, 4 * time.Minute},
		{5 * time.Minute, 7 * time.Minute},
		{5 * time.Minute, 7 * time.Minute},
	} {
		s.spawnVFRDepartures()
		if n := (i + 1) * maxVFRRouteAttempts; len(s.Aircraft) != 0 || depState.VFRAttempts != n {
			t.Errorf("got %d aircraft after %d attempts, want none after %d", len(s.Aircraft), depState.VFRAttempts, n)
		}
		if wait := depState.NextVFRSpawn.Sub(s.State.SimTime); wait < want[0] || wait > want[1] {
			t.Errorf("wait %d is %s, want %s to %s", i, wait, want[0], want[1])
		}
		s.State.SimTime = depState.NextVFRSpawn.Add(time.Second)
	}
}

// A manual launch slot that no route is found for waits as an automatic
// departure does, at the airport's own rate even with the slider at zero.
func TestManualVFRSlotWithoutRoute(t *testing.T) {
	s := NewTestSim(testLogger())
	s.State.DepartureAirports = map[av.ICAOAirportCode]any{}
	// These have no runways, so there are no routes between them.
	seedWeatherAirports(t, s)
	s.STARSComputer = makeSTARSComputer("TEST")
	s.State.LaunchConfig.DepartureMode = LaunchManual
	s.State.LaunchConfig.VFRDepartureRateScale = 0
	s.State.LaunchConfig.VFRAirportRates = map[av.ICAOAirportCode]float32{"KAAA": 10}

	// At 10 an hour, departures are 5.1 to 6.9 minutes apart.
	for i, want := range [][2]time.Duration{
		{time.Minute, time.Minute},
		{2 * time.Minute, 2 * time.Minute},
		{4 * time.Minute, 4 * time.Minute},
		{5 * time.Minute, 7 * time.Minute},
	} {
		s.refillPendingLaunches()
		if s.PendingVFR["KAAA"] != nil {
			t.Fatalf("got a pending flight with no route")
		}
		next := s.vfrSampleRetries["KAAA"].next
		if wait := next.Sub(s.State.SimTime); wait < want[0] || wait > want[1] {
			t.Errorf("wait %d is %s, want %s to %s", i, wait, want[0], want[1])
		}
		// Nothing is tried again before then.
		s.State.SimTime = next.Add(-time.Second)
		s.refillPendingLaunches()
		if s.vfrSampleRetries["KAAA"].next != next {
			t.Errorf("tried again %s early", time.Second)
		}
		s.State.SimTime = next
	}
}

// Flights to an airport where arrivals are holding wait until they have
// landed, and the others take their place.
func TestOpenVFRFlights(t *testing.T) {
	s := NewTestSim(testLogger())
	s.State.DepartureAirports = map[av.ICAOAirportCode]any{}
	seedWeatherAirports(t, s)
	ac := holdingArrival("N111", "KBBB", s.State.SimTime)
	s.Aircraft[ac.ADSBCallsign] = ac

	kaaa, _ := s.currentVFRTraffic().departing("KAAA")
	flights := s.openVFRFlights(kaaa.flights)
	if len(flights) != 1 || flights[0].arrive != "KAAA" {
		t.Errorf("got %v, want only the flights back to KAAA", flights)
	}
}

// seedLongIslandAirports adds KAAA and KBBB, a local flight apart, and KCCC,
// a cross-country flight from both of them, to the airport database and the
// sim. Each has a third of the VFR departures.
func seedLongIslandAirports(t *testing.T, s *Sim) {
	t.Helper()
	s.State.DepartureAirports = map[av.ICAOAirportCode]any{}
	for id, p := range map[av.ICAOAirportCode]math.Point2LL{
		"KAAA": {-73.1, 40.8},
		"KBBB": {-72.8, 40.8},
		"KCCC": {-72.7, 41.9},
	} {
		old, ok := db.DB.Airports[id]
		db.DB.Airports[id] = db.Airport{Id: id, Location: p}
		t.Cleanup(func() {
			if ok {
				db.DB.Airports[id] = old
			} else {
				delete(db.DB.Airports, id)
			}
		})
		s.State.Airports[id] = &av.Airport{Location: p}
		s.State.Airports[id].VFR.Randoms.Rate = 30
		s.State.DepartureAirports[id] = nil
	}
}

const (
	bestVFRWeather = "14005KT 10SM CLR 20/10 A3000"
	lowOvercast    = "14005KT 10SM OVC020 20/10 A3000"
)

// longIslandTime returns a time on a day of June 2026, when the 10th is a
// Wednesday, in New York.
func longIslandTime(t *testing.T, day, hour int) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(2026, time.June, day, hour, 30, 0, 0, loc)
}

func TestVFRTraffic(t *testing.T) {
	const (
		windy = "14018G31KT 10SM CLR 20/10 A3000"
		rain  = "14005KT 5SM RA OVC020 20/15 A3000"
		fog   = "14005KT 1/2SM FG VV002 15/15 A3000"
	)
	const wednesday, saturday = 10, 13

	for _, tc := range []struct {
		name       string
		day, hour  int
		kaaa, rest string // METAR at KAAA and at the other two
		// What share of the best conditions' traffic flies from KAAA, in its
		// pattern and to the other two.
		pattern, kbbb, kccc float32
	}{
		{"best conditions", saturday, 11, bestVFRWeather, bestVFRWeather, 1, 1, 1},
		{"midweek", wednesday, 11, bestVFRWeather, bestVFRWeather, 1, 1, .75},
		{"middle of the night", saturday, 2, bestVFRWeather, bestVFRWeather, .01, .01, .01},
		{"low overcast", saturday, 11, lowOvercast, lowOvercast, .4, .4, .25},
		{"low overcast at the departure airport", saturday, 11, lowOvercast, bestVFRWeather, .4, .4, .25},
		{"low overcast at the destinations", saturday, 11, bestVFRWeather, lowOvercast, 1, .4, .25},
		{"IMC at the destinations", saturday, 11, bestVFRWeather, fog, 1, 0, 0},
		{"gusts", saturday, 11, windy, windy, .2, .2, .2},
		{"rain under a low overcast with 5 miles", saturday, 11, rain, rain,
			.4 * .75 * .45, .4 * .75 * .45, .25 * .75 * .45},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewTestSim(testLogger())
			seedLongIslandAirports(t, s)
			now := longIslandTime(t, tc.day, tc.hour)
			s.State.SimTime = NewSimTime(now)
			for id, text := range map[av.ICAOAirportCode]string{"KAAA": tc.kaaa, "KBBB": tc.rest, "KCCC": tc.rest} {
				setStationMETAR(s, id, wx.MakeMETAR(string(id), now, string(id)+" 101530Z "+text))
			}

			check := func(what string, got, want float32) {
				if math.Abs(got-want) > 1e-4 {
					t.Errorf("%s: got %.4f, want %.4f", what, got, want)
				}
			}
			kaaa, _ := s.currentVFRTraffic().departing("KAAA")
			check("pattern", kaaa.pattern, tc.pattern)
			check("departures", kaaa.departures, (tc.pattern+tc.kbbb+tc.kccc)/3)
			want := map[av.ICAOAirportCode]float32{"KAAA": tc.pattern, "KBBB": tc.kbbb, "KCCC": tc.kccc}
			for _, f := range kaaa.flights {
				check("flights to "+string(f.arrive), f.rate, 10*want[f.arrive])
			}
		})
	}
}

// The waits for VFR traffic pass at the pace that the conditions allow and
// follow them as they change.
func TestSlowVFRClocks(t *testing.T) {
	s := NewTestSim(testLogger())
	seedLongIslandAirports(t, s)
	start := longIslandTime(t, 13, 11)
	s.State.SimTime = NewSimTime(start)
	setWeather := func(text string) {
		for _, id := range []av.ICAOAirportCode{"KAAA", "KBBB", "KCCC"} {
			setStationMETAR(s, id, wx.MakeMETAR(string(id), start, string(id)+" 131530Z "+text))
		}
	}

	depState := &RunwayLaunchState{VFRSpawnRate: 30, NextVFRSpawn: s.State.SimTime.Add(time.Hour)}
	s.DepartureState["KAAA"] = map[av.RunwayID]*RunwayLaunchState{"09": depState}
	pattern := &PatternState{NextSpawn: s.State.SimTime.Add(time.Hour)}
	s.PatternState["KAAA"] = pattern
	s.NextVFFRequest = s.State.SimTime.Add(time.Hour)

	// run lets 10 minutes pass and checks how much of each wait they take off.
	run := func(what string, departure, patternShare, request float32) {
		t.Helper()
		waits := func() [3]time.Duration {
			now := s.State.SimTime
			return [3]time.Duration{depState.NextVFRSpawn.Sub(now), pattern.NextSpawn.Sub(now), s.NextVFFRequest.Sub(now)}
		}
		before := waits()
		for range 600 {
			s.State.SimTime = s.State.SimTime.Add(time.Second)
			s.slowVFRClocks()
		}
		after := waits()
		for i, want := range []float32{departure, patternShare, request} {
			if got := float32((before[i] - after[i]).Seconds()); math.Abs(got-600*want) > 1 {
				t.Errorf("%s: clock %d: %.1f seconds passed, want %.1f", what, i, got, 600*want)
			}
		}
	}

	setWeather(bestVFRWeather)
	run("best conditions", 1, 1, 1)
	setWeather(lowOvercast)
	// Requests go by the traffic of all three airports; from KCCC, the flights
	// to both of the others are cross-country ones.
	run("low overcast", (.4+.4+.25)/3, .4, (5*.4+4*.25)/9)
	setWeather("14005KT 1/2SM FG VV002 15/15 A3000")
	run("IMC", 0, 0, 0)
}

// A VFR route may go to an airport that has no VFR departures of its own. Its
// weather counts, but random flights don't go there.
func TestVFRTrafficRoute(t *testing.T) {
	s := NewTestSim(testLogger())
	seedLongIslandAirports(t, s)
	now := longIslandTime(t, 13, 11)
	s.State.SimTime = NewSimTime(now)
	s.State.Airports["KCCC"].VFR.Randoms.Rate = 0
	s.State.Airports["KAAA"].VFR.Routes = []av.VFRRouteSpec{{Destination: "KCCC", Rate: 10}}
	for id, text := range map[av.ICAOAirportCode]string{
		"KAAA": bestVFRWeather, "KBBB": bestVFRWeather, "KCCC": lowOvercast} {
		setStationMETAR(s, id, wx.MakeMETAR(string(id), now, string(id)+" 131530Z "+text))
	}

	if _, ok := s.currentVFRTraffic().departing("KCCC"); ok {
		t.Error("KCCC has VFR departures")
	}
	kaaa, _ := s.currentVFRTraffic().departing("KAAA")
	rates := make(map[av.ICAOAirportCode]float32)
	for _, f := range kaaa.flights {
		rates[f.arrive] += f.rate
	}
	// KAAA has 40 of the 70 departures an hour, so 40/70 of its 30 random
	// flights return to it.
	for icao, want := range map[av.ICAOAirportCode]float32{
		"KAAA": 30. * 40 / 70, "KBBB": 30. * 30 / 70, "KCCC": 10 * .25} {
		if math.Abs(rates[icao]-want) > 1e-3 {
			t.Errorf("%.3f flights an hour to %s, want %.3f", rates[icao], icao, want)
		}
	}
}

// A VFR from an airport with "beacon_codes" squawks a discrete code from
// them that no aircraft, pending VFR or waiting flight plan has, and 1200
// once they are all in use; an airport without them gives 1200.
func TestVFRBeaconCode(t *testing.T) {
	s := NewTestSim(testLogger())
	s.STARSComputer = makeSTARSComputer("TST")
	s.State.Airports["KAAA"] = &av.Airport{}
	s.State.Airports["KBBB"] = &av.Airport{}
	s.State.Airports["KBBB"].VFR.BeaconCodes = []string{"5300-5304", "5303"}

	if sq := s.vfrBeaconCode("KAAA"); sq != 0o1200 {
		t.Errorf("airport without codes: got %s, want 1200", sq)
	}
	if sq := s.vfrBeaconCode("KZZZ"); sq != 0o1200 {
		t.Errorf("airport not in the scenario: got %s, want 1200", sq)
	}

	// 5301 is squawked, 5302 is assigned to an associated track that
	// hasn't changed its code yet and 5303 waits in a flight plan; that
	// leaves 5304, as 5300 is not discrete.
	s.Aircraft["N1"] = &Aircraft{ADSBCallsign: "N1", Squawk: 0o5301}
	s.Aircraft["N2"] = &Aircraft{ADSBCallsign: "N2", Squawk: 0o1200}
	s.Aircraft["N2"].AssociateFlightPlan(&FlightPlan{ACID: "N2", AssignedSquawk: 0o5302})
	s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans,
		&FlightPlan{ACID: "N3", AssignedSquawk: 0o5303})
	for range 20 {
		if sq := s.vfrBeaconCode("KBBB"); sq != 0o5304 {
			t.Fatalf("got %s, want 5304, the only code free", sq)
		}
	}

	// A VFR held in a manual launch slot has its code already.
	s.PendingVFR = map[av.ICAOAirportCode]*Aircraft{"KBBB": {ADSBCallsign: "N4", Squawk: 0o5304}}
	if sq := s.vfrBeaconCode("KBBB"); sq != 0o1200 {
		t.Errorf("all codes in use: got %s, want 1200", sq)
	}

	// Once an aircraft is gone, its code is free again.
	delete(s.Aircraft, "N1")
	if sq := s.vfrBeaconCode("KBBB"); sq != 0o5301 {
		t.Errorf("got %s, want 5301, freed when N1 left", sq)
	}
}

// makeVFRCodesSim returns a sim with the XTST runway fixture as a VFR
// airport whose VFRs squawk the given codes, with no airspace, terrain or
// weather in their way.
func makeVFRCodesSim(t *testing.T, codes ...string) *Sim {
	t.Helper()
	installIntersectingRunwayFixture(t)
	faaAP := db.DB.Airports["XTST"]

	s := NewTestSim(testLogger())
	s.STARSComputer = makeSTARSComputer("TST")
	s.State.SimTime = patternTestTime
	s.State.NmPerLongitude = testNmPerLongitude
	// Runway 36, which starts away from the origin, where a waypoint
	// would count as unset.
	s.State.VFRRunways["XTST"] = faaAP.Runways[2]
	s.vfrAirspace = db.MakeAirspaceGrid(nil)
	s.vfrTakeoffs = make(map[av.ICAOAirportCode][2]math.Point2LL)
	s.terrain = testTerrain(func(float32) int { return 0 })
	setTestMETAR(s, "XTST", "10SM CLR")
	ap := &av.Airport{Location: faaAP.Location}
	ap.VFR.Randoms.Rate = 10
	ap.VFR.BeaconCodes = codes
	s.State.Airports["XTST"] = ap
	return s
}

// checkVFRCodes checks that the first three of four VFRs from an airport
// with the codes 5301-5303 took one each and the fourth squawks 1200.
func checkVFRCodes(t *testing.T, squawks []av.Squawk) {
	t.Helper()
	got := slices.Clone(squawks[:3])
	slices.Sort(got)
	if !slices.Equal(got, []av.Squawk{0o5301, 0o5302, 0o5303}) || squawks[3] != 0o1200 {
		t.Errorf("got codes %v, want 5301, 5302 and 5303 in some order and then 1200", squawks)
	}
}

// VFR departures from an airport with "beacon_codes" squawk its codes,
// each one a different code, and 1200 once they are all in use.
func TestVFRDeparturesSquawkAirportCodes(t *testing.T) {
	s := makeVFRCodesSim(t, "5301-5303")
	s.DepartureState["XTST"] = map[av.RunwayID]*RunwayLaunchState{"36": {}}

	var squawks []av.Squawk
	for len(squawks) < 4 {
		// Finding a route may take a few tries.
		var ac *Aircraft
		var err error
		for range 20 {
			if ac, err = s.createUncontrolledVFRDeparture("XTST", "XTST", "", nil, s.currentCallsigns(), ""); err == nil {
				break
			}
		}
		if err != nil {
			t.Fatalf("no VFR departure after %v: %v", squawks, err)
		}
		s.addDepartureToPool(ac, "36", 0)
		squawks = append(squawks, ac.Squawk)
	}
	checkVFRCodes(t, squawks)

	// Without codes, they squawk 1200.
	s = makeVFRCodesSim(t)
	if ac, err := s.createUncontrolledVFRDeparture("XTST", "XTST", "", nil, nil, ""); err != nil {
		t.Fatal(err)
	} else if ac.Squawk != 0o1200 {
		t.Errorf("airport without codes: got %s, want 1200", ac.Squawk)
	}
}

// The codes airports' VFRs squawk are taken out of the ERAM and STARS code
// pools, so that no flight plan is given one of them.
func TestReserveVFRBeaconCodes(t *testing.T) {
	s := NewTestSim(testLogger())
	s.LocalCodePool = av.MakeLocalSquawkCodePool(av.LocalSquawkCodePoolSpecifier{})
	s.ERAMComputer = makeERAMComputer("ZOB", s.LocalCodePool)
	ap := &av.Airport{}
	ap.VFR.BeaconCodes = []string{"5301-5377", "0201-0277"}
	s.reserveVFRBeaconCodes(map[av.ICAOAirportCode]*av.Airport{"CYXU": ap, "KAAA": {}})

	for _, sq := range []av.Squawk{0o5301, 0o5340, 0o5377} {
		if s.ERAMComputer.SquawkCodePool.InInitialPool(sq) {
			t.Errorf("%s still in the ERAM pool", sq)
		}
	}
	if !s.ERAMComputer.SquawkCodePool.InInitialPool(0o5501) {
		t.Error("5501 taken out of the ERAM pool")
	}
	if s.LocalCodePool.InInitialPool(0o0201) || s.LocalCodePool.InInitialPool(0o0277) {
		t.Error("0201-0277 still in the STARS pool")
	}
	if !s.LocalCodePool.InInitialPool(0o0301) {
		t.Error("0301 taken out of the STARS pool")
	}
}
