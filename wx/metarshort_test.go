// wx/metarshort_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"bytes"
	"compress/flate"
	"reflect"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"

	"github.com/vmihailenco/msgpack/v5"
)

func testReport(reportTime, raw string, temp, dew, altim float32, dir *int, speed, gust int) METAR {
	m := METAR{
		ICAO:        "KCLE",
		ReportTime:  reportTime,
		Temperature: av.MakeTemperatureFromCelsius(temp),
		Dewpoint:    av.MakeTemperatureFromCelsius(dew),
		Altimeter:   altim,
		WindDir:     dir,
		WindSpeed:   speed,
		Raw:         raw,
	}
	if gust > 0 {
		m.WindGust = &gust
	}
	var err error
	if m.Time, err = parseMETARTime(reportTime); err != nil {
		panic(err)
	}
	return m
}

func intPtr(v int) *int { return &v }

func withICAO(reports []METAR, icao string) []METAR {
	r := append([]METAR{}, reports...)
	for i := range r {
		r[i].ICAO = icao
	}
	return r
}

// testReports has a year boundary, a gap of more than a year, both report
// time layouts, a raw text with a newline, one with a control byte and a
// report filed twice.
func testReports() []METAR {
	return []METAR{
		testReport("2024-12-31 20:00:00", "METAR KCLE 311951Z 27012G22KT 10SM FEW045 M02/M07 A2992 RMK AO2 SLP140 T10221072",
			-2.2, -7.2, 1013.2, intPtr(270), 12, 22),
		testReport("2025-01-01 00:00:00", "METAR KCLE 312351Z VRB03KT 10SM CLR M03/M07 A2994 RMK AO2 T10281067",
			-2.8, -6.7, 1013.9, nil, 3, 0),
		testReport("2025-01-01 00:20:00", "SPECI KCLE 010020Z 00000KT 2SM BR OVC004 M03/M04 A2994",
			-3, -4, 1013.9, intPtr(0), 0, 0),
		testReport("2025-01-01 01:00:00", "METAR KCLE 010051Z 5MPS 2SM BR OVC004 M03/M04 A2994 RMK \x01 AO2",
			-3, -4, 1013.9, intPtr(240), 10, 0),
		testReport("2025-01-01 02:00:00", "METAR KCLE 010151Z 24010KT 3SM BR OVC006\nM03/M04 A2994",
			-3, -4, 1013.9, intPtr(240), 10, 0),
		testReport("2026-06-01T13:00:00.000Z", "METAR KCLE 011251Z 18008KT 10SM SCT250 24/18 A3001 RMK AO2 SLP160 T02390183",
			23.9, 18.3, 1016.3, intPtr(180), 8, 0),
		testReport("2026-06-01T14:00:00.000Z", "METAR KCLE 011351Z 19009KT 10SM SCT250 25/18 A3001 RMK AO2 SLP160 T02500178",
			25, 17.8, 1016.3, intPtr(190), 9, 0),
		testReport("2026-06-01T14:02:00.000Z", "METAR KCLE 011351Z 19009KT 10SM SCT250 25/18 A3001 RMK AO2 SLP160 T02500178",
			25, 17.8, 1016.3, intPtr(190), 9, 0),
	}
}

// withoutNewline is testReports without the report whose raw text has a
// newline, so that the raw texts are joined.
func withoutNewline() []METAR {
	r := testReports()
	return append(r[:4], r[5:]...)
}

// oldFormat compresses reports as airports were before zstd.
func oldFormat(t *testing.T, reports []METAR) []byte {
	soa, err := MakeMETARSOA(reports)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if err := msgpack.NewEncoder(fw).Encode(soa); err != nil {
		t.Fatal(err)
	}
	if err := fw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// validDecoded is what reports decode to once stored: at their valid times,
// with the gust always set.
func validDecoded(t *testing.T, reports []METAR) []METAR {
	soa, err := MakeMETARSOA(ValidMETAR(reports))
	if err != nil {
		t.Fatal(err)
	}
	return soa.Decode("KCLE")
}

func TestValidTime(t *testing.T) {
	for _, c := range []struct{ filed, raw, want string }{
		{"2025-07-24 14:00:00", "KAAC 241352Z 18013G18KT", "2025-07-24 13:52:00"}, // filed at the next hour
		{"2025-07-24 13:00:00", "CYQG 241300Z AUTO 22010KT", "2025-07-24 13:00:00"},
		{"2025-01-01 00:00:00", "METAR KCLE 312351Z VRB03KT", "2024-12-31 23:51:00"},         // the month and year before
		{"2026-02-21T17:00:00.000Z", "METAR KADM 211750Z 33012G17KT", "2026-02-21 17:50:00"}, // filed before it
		{"2025-03-01 00:00:00", "KCLE 302351Z 27010KT", "2025-03-01 00:00:00"},               // no 30 February
		{"2025-03-10 12:00:00", "KCLE 011151Z 27010KT", "2025-03-10 12:00:00"},               // more than two days apart
		{"2026-09-19T14:00:00.000Z", "METAR KNSI q98353Z AUTO", "2026-09-19 14:00:00"},       // no ddhhmmZ group
		{"2026-02-11T22:00:00.000Z", "METAR KBLV 2155Z COR", "2026-02-11 22:00:00"},
	} {
		m := testReport(c.filed, c.raw, 0, 0, 1013, nil, 0, 0)
		if got := validTime(m).Format(time.DateTime); got != c.want {
			t.Errorf("%s %q: valid at %s, want %s", c.filed, c.raw, got, c.want)
		}
	}
}

func TestValidMETAR(t *testing.T) {
	reports := testReports()
	got := ValidMETAR(reports)
	// The report filed twice is there once.
	if len(got) != len(reports)-1 {
		t.Fatalf("%d reports, want %d", len(got), len(reports)-1)
	}
	for i, m := range got {
		if m.ReportTime != m.Time.Format(time.DateTime) {
			t.Errorf("report %d: report time %q, time %v", i, m.ReportTime, m.Time)
		}
		if i > 0 && m.Time.Before(got[i-1].Time) {
			t.Errorf("report %d out of order", i)
		}
	}
	if got[0].ReportTime != "2024-12-31 19:51:00" || got[6].ReportTime != "2026-06-01 13:51:00" {
		t.Errorf("valid times %q ... %q", got[0].ReportTime, got[6].ReportTime)
	}
	if again := ValidMETAR(got); !reflect.DeepEqual(again, got) {
		t.Errorf("ValidMETAR changed its own result")
	}
}

func TestShortenRaw(t *testing.T) {
	for i, m := range validDecoded(t, testReports()) {
		short := shortenRaw(m)
		if got := expandRaw(short, m); got != m.Raw {
			t.Errorf("report %d: %q rebuilds as %q", i, m.Raw, got)
		}
		switch i {
		case 0:
			if want := "METAR \x01 \x06 \x02 10SM FEW045 \x03 \x04 RMK AO2 SLP140 \x05"; short != want {
				t.Errorf("shortened to %q, want %q", short, want)
			}
		case 3:
			// A control byte in the text: kept as is.
			if want := "\x00" + m.Raw; short != want {
				t.Errorf("shortened to %q, want %q", short, want)
			}
		}
	}
}

func TestCompressedMETARRoundTrip(t *testing.T) {
	reports := testReports()
	cm := NewCompressedMETAR()
	if err := cm.SetAirportMETAR("KCLE", reports); err != nil {
		t.Fatal(err)
	}
	if err := cm.SetAirportMETAR("KCLX", withICAO(withoutNewline(), "KCLX")); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := cm.Save(&buf); err != nil {
		t.Fatal(err)
	}
	cm, err := LoadCompressedMETAR(&buf)
	if err != nil {
		t.Fatal(err)
	}

	got, err := cm.GetAirportMETAR("KCLE")
	if err != nil {
		t.Fatal(err)
	}
	if want := validDecoded(t, reports); !reflect.DeepEqual(got, want) {
		t.Errorf("decoded %+v, want %+v", got, want)
	}

	jsoa, err := cm.GetAirportMETARSOA("KCLX")
	if err != nil {
		t.Fatal(err)
	}
	if len(jsoa.Raw) != 1 {
		t.Errorf("%d raw strings, want them joined in one", len(jsoa.Raw))
	}
	got = jsoa.Decode("KCLX")
	want := ValidMETAR(withoutNewline())
	if len(got) != len(want) {
		t.Fatalf("%d reports, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i].Raw != want[i].Raw || got[i].ReportTime != want[i].ReportTime {
			t.Errorf("report %d decoded as %q %q", i, got[i].ReportTime, got[i].Raw)
		}
	}
}

func TestCompressedMETAROldFormat(t *testing.T) {
	reports := testReports()
	soa, err := MakeMETARSOA(reports)
	if err != nil {
		t.Fatal(err)
	}
	want := soa.Decode("KCLE")

	// A file with an airport in each format. The old one keeps its times.
	cm := NewCompressedMETAR()
	cm.SetCompressedAirportMETAR("KCLE", oldFormat(t, reports))
	if err := cm.SetAirportMETAR("KBKL", withICAO(reports, "KBKL")); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := cm.Save(&buf); err != nil {
		t.Fatal(err)
	}
	cm, err = LoadCompressedMETAR(&buf)
	if err != nil {
		t.Fatal(err)
	}

	got, err := cm.GetAirportMETAR("KCLE")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("old format decoded %+v, want %+v", got, want)
	}
	if _, err := cm.GetAirportMETAR("KBKL"); err != nil {
		t.Error(err)
	}
}

func TestCompressedMETARDecodeWindow(t *testing.T) {
	all := testReports()
	// The raw texts are joined in the second set.
	for _, reports := range [][]METAR{all, withoutNewline()} {
		valid, err := MakeMETARSOA(ValidMETAR(reports))
		if err != nil {
			t.Fatal(err)
		}
		cm := NewCompressedMETAR()
		if err := cm.SetAirportMETAR("KCLE", reports); err != nil {
			t.Fatal(err)
		}
		soa, err := cm.GetAirportMETARSOA("KCLE")
		if err != nil {
			t.Fatal(err)
		}

		for _, start := range []time.Time{
			all[0].Time.Add(-time.Hour),           // before the first report
			all[0].Time.Add(2 * time.Hour),        // across the year boundary
			all[2].Time,                           // at a report
			all[4].Time.Add(200 * 24 * time.Hour), // in the gap of more than a year
			all[5].Time.Add(-time.Hour),           // just before the gap's end
			all[len(all)-1].Time.Add(time.Minute), // after the last report
		} {
			for _, d := range []time.Duration{time.Hour, 24 * time.Hour, 7 * 24 * time.Hour} {
				want := valid.DecodeWindow("KCLE", start, d)
				if got := soa.DecodeWindow("KCLE", start, d); !reflect.DeepEqual(got, want) {
					t.Errorf("window %v %v: got %+v, want %+v", start, d, got, want)
				}
			}
		}
	}

	// A report is current from its valid time: at 13:55 the 1351Z report,
	// though the archive filed it at 14:00.
	cm := NewCompressedMETAR()
	if err := cm.SetAirportMETAR("KCLE", all); err != nil {
		t.Fatal(err)
	}
	soa, err := cm.GetAirportMETARSOA("KCLE")
	if err != nil {
		t.Fatal(err)
	}
	w := soa.DecodeWindow("KCLE", time.Date(2026, 6, 1, 13, 55, 0, 0, time.UTC), time.Minute)
	if len(w) != 1 || w[0].Raw != all[6].Raw {
		t.Errorf("at 13:55: %+v, want the 1351Z report", w)
	}
}

func TestCompressedMETAROneReport(t *testing.T) {
	// A single report, filed in the layout that ends in Z.
	reports := testReports()[5:6]
	cm := NewCompressedMETAR()
	if err := cm.SetAirportMETAR("KCLE", reports); err != nil {
		t.Fatal(err)
	}
	got, err := cm.GetAirportMETAR("KCLE")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ReportTime != "2026-06-01 12:51:00" || got[0].Raw != reports[0].Raw {
		t.Errorf("decoded %+v", got)
	}
}
