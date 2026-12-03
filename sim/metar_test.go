// sim/metar_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/wx"
)

// A sim that runs past the day of reports it loaded reads the next ones,
// keeps a station's outage as a gap, and looks a silent station up again at
// most once an hour.
func TestAdvanceMETARPastLoadedDay(t *testing.T) {
	start := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	var all []wx.METAR
	for h := range 72 {
		if h >= 46 && h <= 52 {
			continue // the station is down
		}
		ts := start.Add(time.Duration(h) * time.Hour)
		all = append(all, wx.METAR{ICAO: "KMTC", ReportTime: ts.Format(time.DateTime), Time: ts,
			Raw: fmt.Sprintf("KMTC %02d%02d00Z", ts.Day(), ts.Hour())})
	}
	soa, err := wx.MakeMETARSOA(all)
	if err != nil {
		t.Fatal(err)
	}

	calls := 0
	defer func(f func(av.ICAOAirportCode, time.Time, time.Duration) []wx.METAR) { metarWindow = f }(metarWindow)
	metarWindow = func(icao av.ICAOAirportCode, start time.Time, d time.Duration) []wx.METAR {
		calls++
		return soa.DecodeWindow(string(icao), start, d)
	}

	s := &Sim{
		State:           &CommonState{},
		METAR:           map[av.ICAOAirportCode][]wx.METAR{"KMTC": soa.DecodeWindow("KMTC", start, 24*time.Hour)},
		ATISChangedTime: map[av.ICAOAirportCode]Time{},
	}
	for now := start; now.Before(start.Add(75 * time.Hour)); now = now.Add(time.Minute) {
		s.State.SimTime = NewSimTime(now)
		s.advanceMETAR()

		var want time.Time
		for _, m := range all {
			if m.Time.Before(now) {
				want = m.Time
			}
		}
		if got := s.State.METAR["KMTC"].Time; !want.IsZero() && !got.Equal(want) {
			t.Fatalf("at %s: report of %s; want %s", now.Format(time.DateTime), got.Format(time.DateTime),
				want.Format(time.DateTime))
		}
	}
	// The loaded day runs out at 24h and 46h (the second day's last report is
	// before the outage) and at 71h; after the last report, one look an hour.
	if calls != 6 {
		t.Errorf("looked up %d times; want 6", calls)
	}
}
