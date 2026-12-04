// wx/metar_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// wx/metar_test.go
package wx

import (
	"bytes"
	"math"
	"reflect"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"

	"encoding/json"
	"github.com/vmihailenco/msgpack/v5"
)

func TestEffectiveVisualRangeSurface(t *testing.T) {
	// 3 SM surface vis, ground level → ~3 SM in NM.
	m := METAR{Raw: "KJFK 3SM BKN050"}
	got := m.EffectiveVisualRange(0, 0)
	want := float32(3 * 0.8690)
	if math.Abs(float64(got-want)) > 0.1 {
		t.Errorf("EffectiveVisualRange(3SM, 0, 0) = %.3f, want ~%.3f", got, want)
	}
}

func TestEffectiveVisualRangeAltitudeBonus(t *testing.T) {
	// At altitude the slant-path integral expands effective range beyond surface vis.
	m := METAR{Raw: "KJFK 3SM BKN080"}
	surface := m.EffectiveVisualRange(0, 0)
	aloft := m.EffectiveVisualRange(5000, 0)
	if aloft <= surface {
		t.Errorf("expected altitude bonus: surface=%.2f aloft=%.2f", surface, aloft)
	}
}

func TestEffectiveVisualRangeCap(t *testing.T) {
	// 10SM at high altitude should be capped at maxVisualRangeNM (25 NM).
	m := METAR{Raw: "KJFK 10SM CLR"}
	got := m.EffectiveVisualRange(20000, 0)
	if got > maxVisualRangeNM {
		t.Errorf("EffectiveVisualRange exceeded cap: %.2f > %.2f", got, float32(maxVisualRangeNM))
	}
	if got < maxVisualRangeNM-0.1 {
		t.Errorf("expected cap at %.2f NM for 10SM + high altitude, got %.2f", float32(maxVisualRangeNM), got)
	}
}

func TestEffectiveVisualRangeObscurationPenalty(t *testing.T) {
	clear := METAR{Raw: "KJFK 5SM BKN050"}
	haze := METAR{Raw: "KJFK 5SM HZ BKN050"}
	if haze.EffectiveVisualRange(0, 0) >= clear.EffectiveVisualRange(0, 0) {
		t.Errorf("expected obscuration penalty: clear=%.2f haze=%.2f",
			clear.EffectiveVisualRange(0, 0), haze.EffectiveVisualRange(0, 0))
	}
}

func TestEffectiveVisualRangeUnparseable(t *testing.T) {
	// Missing visibility field → conservative cap.
	m := METAR{Raw: "KJFK BKN050"}
	if got := m.EffectiveVisualRange(0, 0); got != maxVisualRangeNM {
		t.Errorf("unparseable visibility: got %.2f, want %.2f", got, float32(maxVisualRangeNM))
	}
}

func TestMETARJSONRoundTripWindDir(t *testing.T) {
	dir := 150
	orig := METAR{
		ICAO:       "KBDR",
		WindDir:    &dir,
		WindSpeed:  5,
		Raw:        "KBDR 160052Z 15005KT 10SM CLR 24/21 A3017",
		ReportTime: "2025-08-16 01:00:00",
	}

	data, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	var got METAR
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	if got.WindDir == nil {
		t.Fatalf("WindDir nil after round-trip; JSON was: %s", string(data))
	}
	if *got.WindDir != 150 {
		t.Errorf("WindDir = %d, want 150", *got.WindDir)
	}
	if got.ICAO != "KBDR" {
		t.Errorf("ICAO = %q, want KBDR", got.ICAO)
	}
}

func TestMETARJSONRoundTripVRB(t *testing.T) {
	orig := METAR{
		ICAO:       "KCDW",
		WindDir:    nil,
		WindSpeed:  4,
		Raw:        "KCDW 241653Z VRB04KT 10SM",
		ReportTime: "2025-08-24 16:53:00",
	}

	data, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	var got METAR
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	if got.WindDir != nil {
		t.Errorf("WindDir = &%d, want nil", *got.WindDir)
	}
}

func TestMETARObservation(t *testing.T) {
	cases := []struct {
		raw, want string
	}{
		{"KJFK 061351Z 18017G25KT 10SM", "KJFK 061351Z 18017G25KT 10SM"},
		{"KJFK 061351Z 18017G25KT 10SM RMK AO2 SLP985 T01440111", "KJFK 061351Z 18017G25KT 10SM"},
		{"", ""},
	}
	for _, c := range cases {
		m := METAR{Raw: c.raw}
		if got := m.Observation(); got != c.want {
			t.Errorf("Observation(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestMETARFlightConditions(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		vis     float32 // -1 if none
		ceiling int     // 0 if none
		vmc     bool
	}{
		{"station id ending in SM", "KISM 241356Z 17006KT 10SM CLR 29/25 A3015 RMK AO2 SLP210", 10, 0, true},
		{"low and broken", "KJFK 061351Z 18017G25KT 2SM BR BKN008 OVC015 12/11 A2985", 2, 800, false},
		{"whole and fractional miles", "KJFK 061351Z 18017KT 1 1/2SM BR OVC004 12/11 A2985", 1.5, 400, false},
		{"less than a quarter mile", "KJFK 061351Z 00000KT M1/4SM FG VV001 12/12 A2985", 0.25, 100, false},
		{"more than six miles", "KBOI 211720Z 13008KT P6SM SKC", 6, 0, true},
		{"cloud type after the height", "KJFK 061351Z 18017KT 10SM BKN030CB 22/18 A2985", 10, 3000, true},
		{"no visibility reported", "KFDK 250215Z AUTO 00000KT CLR 27/21 A3009 RMK AO2", -1, 0, true},
		{"no visibility under a low ceiling", "KNSI 231302Z AUTO 30003KT BKN008 BKN100 16/16 A2982", -1, 800, false},
		{"BKN in the remarks", "KEKM 250015Z 33005KT 10SM SCT021 19/17 A2998 RMK AO2 SCT V BKN", 10, 0, true},
		{"layer without a height", "KJFK 061351Z AUTO 18017KT 10SM BKN/// OVC050 22/18 A2985", 10, 5000, true},
		{"no report", "", -1, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := METAR{Raw: c.raw}
			vis, err := m.Visibility()
			if c.vis < 0 {
				if err == nil {
					t.Errorf("Visibility = %.2f, want none", vis)
				}
			} else if err != nil || math.Abs(float64(vis-c.vis)) > 1e-4 {
				t.Errorf("Visibility = %.2f, %v; want %.2f", vis, err, c.vis)
			}
			if ceil, ok := m.Ceiling(); ceil != c.ceiling || ok != (c.ceiling > 0) {
				t.Errorf("Ceiling = %d, %v; want %d", ceil, ok, c.ceiling)
			}
			if vmc := m.IsVMC(); vmc != c.vmc {
				t.Errorf("IsVMC = %v, want %v", vmc, c.vmc)
			}
		})
	}
}

func TestMETARUnmarshalAPIShape(t *testing.T) {
	data := `{"icaoId":"KJFK","reportTime":"2026-05-06T14:00:00.000Z","temp":14.4,"dewp":11.1,"wdir":180,"wspd":17,"wgst":25,"altim":1010.6,"rawOb":"METAR KJFK 061351Z 18017G25KT 10SM"}`

	var m METAR
	if err := json.Unmarshal([]byte(data), &m); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	if m.ICAO != "KJFK" {
		t.Errorf("ICAO = %q, want KJFK", m.ICAO)
	}
	if m.WindDir == nil || *m.WindDir != 180 {
		got := "nil"
		if m.WindDir != nil {
			got = string(rune('0' + *m.WindDir))
		}
		t.Errorf("WindDir = %s, want &180", got)
	}
	if m.WindSpeed != 17 {
		t.Errorf("WindSpeed = %d, want 17", m.WindSpeed)
	}
}

func TestMETARUnmarshalVariableWind(t *testing.T) {
	cases := map[string]string{
		"VRB string": `{"icaoId":"KSFO","wdir":"VRB","wspd":4,"rawOb":"","reportTime":"2025-08-16 01:00:00"}`,
		"null":       `{"icaoId":"KSFO","wdir":null,"wspd":4,"rawOb":"","reportTime":"2025-08-16 01:00:00"}`,
		"missing":    `{"icaoId":"KSFO","wspd":4,"rawOb":"","reportTime":"2025-08-16 01:00:00"}`,
	}
	for name, data := range cases {
		var m METAR
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			t.Errorf("[%s] Unmarshal: %v", name, err)
			continue
		}
		if m.WindDir != nil {
			t.Errorf("[%s] WindDir = &%d, want nil", name, *m.WindDir)
		}
	}
}

func TestMETARSOADecodeWindow(t *testing.T) {
	start := time.Date(2024, time.January, 15, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name    string
		reports []time.Duration
		want    []time.Duration
	}{
		{name: "empty"},
		{
			name:    "all reports precede start",
			reports: []time.Duration{-2 * time.Hour, -time.Hour},
			want:    []time.Duration{-time.Hour},
		},
		{
			name:    "next report at window end",
			reports: []time.Duration{-2 * time.Hour, -time.Hour, time.Hour},
			want:    []time.Duration{-time.Hour},
		},
		{
			name:    "next report after window end",
			reports: []time.Duration{-2 * time.Hour, -time.Hour, 2 * time.Hour},
			want:    []time.Duration{-time.Hour},
		},
		{
			name:    "preceding and in-window reports",
			reports: []time.Duration{-2 * time.Hour, -time.Hour, 30 * time.Minute, time.Hour},
			want:    []time.Duration{-time.Hour, 30 * time.Minute},
		},
		{
			name:    "report at start replaces preceding",
			reports: []time.Duration{-time.Hour, 0, 30 * time.Minute, time.Hour},
			want:    []time.Duration{0, 30 * time.Minute},
		},
		{
			name:    "only reports outside window",
			reports: []time.Duration{time.Hour, 2 * time.Hour},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var reports []METAR
			for _, offset := range tt.reports {
				reportTime := start.Add(offset)
				reports = append(reports, METAR{
					ICAO:       "KJFK",
					Time:       reportTime,
					ReportTime: reportTime.Format(time.RFC3339),
				})
			}
			var soa METARSOA
			if len(reports) > 0 {
				var err error
				soa, err = MakeMETARSOA(reports)
				if err != nil {
					t.Fatal(err)
				}
			}
			got := soa.DecodeWindow("KJFK", start, time.Hour)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d reports, want %d", len(got), len(tt.want))
			}
			for i, offset := range tt.want {
				if want := start.Add(offset); !got[i].Time.Equal(want) {
					t.Errorf("report %d time = %v, want %v", i, got[i].Time, want)
				}
			}
		})
	}
}

func TestCompressedMETARMsgpackSerialization(t *testing.T) {
	// Create test METAR data
	testTime, _ := time.Parse(time.RFC3339, "2024-01-15T12:00:00Z")
	testMETARs := []METAR{
		{
			ICAO:        "KJFK",
			Time:        testTime,
			Temperature: av.MakeTemperatureFromCelsius(15.5),
			Dewpoint:    av.MakeTemperatureFromCelsius(10.2),
			Altimeter:   1013.2,
			WindSpeed:   10,
			Raw:         "KJFK 151200Z 10010KT RMK AO2 SLP192 T02170172 10233 20189 58004",
			ReportTime:  "2024-01-15T12:00:00Z",
		},
	}

	// Create CompressedMETAR and add data
	cm := NewCompressedMETAR()
	if err := cm.SetAirportMETAR("KJFK", testMETARs); err != nil {
		t.Fatalf("SetAirportMETAR failed: %v", err)
	}
	laxMETARs := []METAR{testMETARs[0]}
	laxMETARs[0].ICAO = "KLAX"
	if err := cm.SetAirportMETAR("KLAX", laxMETARs); err != nil {
		t.Fatalf("SetAirportMETAR failed: %v", err)
	}

	// Marshal to msgpack
	data, err := msgpack.Marshal(cm)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	if len(data) == 0 {
		t.Fatal("Marshaled data is empty - custom MarshalMsgpack may not be working")
	}

	// Unmarshal back
	var cm2 CompressedMETAR
	if err := msgpack.Unmarshal(data, &cm2); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	// Verify data was preserved
	if cm2.Len() != 2 {
		t.Errorf("Expected 2 airports, got %d", cm2.Len())
	}

	// Verify we can retrieve the data
	metars, err := cm2.GetAirportMETAR("KJFK")
	if err != nil {
		t.Fatalf("GetAirportMETAR failed: %v", err)
	}

	if len(metars) != 1 {
		t.Errorf("Expected 1 METAR, got %d", len(metars))
	}

	if metars[0].ICAO != "KJFK" {
		t.Errorf("Expected ICAO 'KJFK', got '%s'", metars[0].ICAO)
	}
	if metars[0].Temperature.Celsius() != 15.5 {
		t.Errorf("Expected Temperature 15.5, got %f", metars[0].Temperature.Celsius())
	}
	if metars[0].Raw != "KJFK 151200Z 10010KT RMK AO2 SLP192 T02170172 10233 20189 58004" {
		t.Errorf("Expected Raw with RMK preserved, got '%s'", metars[0].Raw)
	}
}

func TestCompressedMETARSaveLoad(t *testing.T) {
	// Create test METAR data
	testTime, _ := time.Parse(time.RFC3339, "2024-01-15T12:00:00Z")
	testMETARs := []METAR{
		{
			ICAO:        "KORD",
			Time:        testTime,
			Temperature: av.MakeTemperatureFromCelsius(5.0),
			Dewpoint:    av.MakeTemperatureFromCelsius(2.0),
			Altimeter:   1015.0,
			WindSpeed:   15,
			Raw:         "KORD 151200Z 15015KT",
			ReportTime:  "2024-01-15T12:00:00Z",
		},
	}

	// Create and populate CompressedMETAR
	cm := NewCompressedMETAR()
	if err := cm.SetAirportMETAR("KORD", testMETARs); err != nil {
		t.Fatalf("SetAirportMETAR failed: %v", err)
	}
	bosMETARs := []METAR{testMETARs[0]}
	bosMETARs[0].ICAO = "KBOS"
	if err := cm.SetAirportMETAR("KBOS", bosMETARs); err != nil {
		t.Fatalf("SetAirportMETAR failed: %v", err)
	}

	// Save to buffer
	var buf bytes.Buffer
	if err := cm.Save(&buf); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	if buf.Len() == 0 {
		t.Fatal("Saved data is empty")
	}

	// Load from buffer
	cm2, err := LoadCompressedMETAR(&buf)
	if err != nil {
		t.Fatalf("LoadCompressedMETAR failed: %v", err)
	}

	// Verify data was preserved
	if cm2.Len() != 2 {
		t.Errorf("Expected 2 airports after load, got %d", cm2.Len())
	}

	// Verify we can retrieve the data
	metars, err := cm2.GetAirportMETAR("KORD")
	if err != nil {
		t.Fatalf("GetAirportMETAR failed: %v", err)
	}

	if len(metars) != 1 {
		t.Errorf("Expected 1 METAR, got %d", len(metars))
	}

	if metars[0].ICAO != "KORD" {
		t.Errorf("Expected ICAO 'KORD', got '%s'", metars[0].ICAO)
	}
	if metars[0].Temperature.Celsius() != 5.0 {
		t.Errorf("Expected Temperature 5.0, got %f", metars[0].Temperature.Celsius())
	}
	if metars[0].Raw != "KORD 151200Z 15015KT" {
		t.Errorf("Expected Raw 'KORD 151200Z 15015KT', got '%s'", metars[0].Raw)
	}
}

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
