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

	"github.com/vmihailenco/msgpack/v5"
)

func withICAO(reports []METAR, icao string) []METAR {
	r := append([]METAR{}, reports...)
	for i := range r {
		r[i].ICAO = icao
	}
	return r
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
