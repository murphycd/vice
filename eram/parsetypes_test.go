// eram/parsetypes_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// TestFixesAndTrackParser checks what QU amends a route with: fixes or
// locations, then the track, given by its FLID or clicked. A number there is
// the count of minutes QU displays a route for, not a fix.
func TestFixesAndTrackParser(t *testing.T) {
	db.InitDB()
	ctx := &scope.Context{Client: &client.ControlClient{}}
	ctx.Client.State.Fixes = map[string]math.Point2LL{"ALPHA": {-73, 40}}
	ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{
		"AAL123": {
			RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123"},
			FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123"},
		},
	}

	clicked := &CommandInput{mousePositions: []math.Point2LL{{-73, 40}}, trackCallsigns: []av.ADSBCallsign{"AAL123"}}
	// Picks at ALPHA and in the South Atlantic, far from any fix, then the track
	picked := &CommandInput{mousePositions: []math.Point2LL{{-73, 40}, {-30.5, -40.25}, {-73, 40}},
		trackCallsigns: []av.ADSBCallsign{"AAL123", "", "AAL123"}}

	var p fixesAndTrackParser
	for _, tc := range []struct {
		text  string
		input *CommandInput
		fixes []string // nil if the text isn't a route amendment
	}{
		{"GDM BOSOX 123", &CommandInput{}, []string{"GDM", "BOSOX"}},
		{"ALPHA090030 BOSOX 123", &CommandInput{}, []string{"ALPHA090030", "BOSOX"}},
		{"GDM " + locationSymbol, clicked, []string{"GDM"}},
		{locationSymbol + " " + locationSymbol + " " + locationSymbol, picked, []string{"ALPHA", "4015S/03030W"}},
		{locationSymbol + " GDM " + locationSymbol + " " + locationSymbol, picked, []string{"ALPHA", "GDM", "4015S/03030W"}},
		// A picked last point stays a location, even on a fix.
		{"GDM " + locationSymbol + " " + locationSymbol, &CommandInput{mousePositions: []math.Point2LL{{-73, 40}, {-73, 40}},
			trackCallsigns: []av.ADSBCallsign{"", "AAL123"}}, []string{"GDM", "4000N/07300W"}},
		{"20 " + locationSymbol, clicked, nil},
		{"BOSOX 999", &CommandInput{}, nil},
		{"BOSOX", &CommandInput{}, nil},
	} {
		v, _, ok, err := p.Parse(nil, ctx, tc.input, tc.text)
		if err != nil {
			t.Errorf("%q: %v", tc.text, err)
			continue
		}
		if ok != (tc.fixes != nil) {
			t.Errorf("%q: parsed %v, want %v", tc.text, ok, tc.fixes != nil)
			continue
		}
		if !ok {
			continue
		}
		ft := v.(fixesAndTrack)
		if !slices.Equal(ft.fixes, tc.fixes) || ft.trk == nil || ft.trk.ADSBCallsign != "AAL123" {
			t.Errorf("%q: got fixes %v for %v, want %v for AAL123", tc.text, ft.fixes, ft.trk, tc.fixes)
		}
	}
}

// /OK may come anywhere before the track of a route amendment (Table B-1).
func TestFixesAndTrackOverride(t *testing.T) {
	ctx := &scope.Context{Client: &client.ControlClient{}}
	ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{
		"AAL123": {
			RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123"},
			FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123"},
		},
	}

	var p fixesAndTrackParser
	for _, tc := range []struct {
		text     string
		fixes    []string // nil if the text isn't a route amendment
		override bool
	}{
		{"/OK GDM BOSOX 123", []string{"GDM", "BOSOX"}, true},
		{"GDM /OK BOSOX 123", []string{"GDM", "BOSOX"}, true},
		{"GDM BOSOX /OK 123", []string{"GDM", "BOSOX"}, true},
		{"GDM BOSOX 123", []string{"GDM", "BOSOX"}, false},
		{"GDM 123 /OK", nil, false},
		{"/OK 123", nil, false},
	} {
		v, _, ok, err := p.Parse(nil, ctx, &CommandInput{}, tc.text)
		if err != nil || ok != (tc.fixes != nil) {
			t.Errorf("%q: parsed %v, error %v; want %v", tc.text, ok, err, tc.fixes != nil)
			continue
		}
		if !ok {
			continue
		}
		if ft := v.(fixesAndTrack); !slices.Equal(ft.fixes, tc.fixes) || ft.override != tc.override {
			t.Errorf("%q: got fixes %v, override %v; want %v, %v", tc.text, ft.fixes, ft.override, tc.fixes, tc.override)
		}
	}
}

// QU displays the routes of up to 15 flights, given by typed FLIDs separated
// by slashes (Table B-1).
func TestQUFLIDsParser(t *testing.T) {
	ctx := &scope.Context{Client: &client.ControlClient{}}
	ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{}
	var many []string
	for i := range 16 {
		cs := av.ADSBCallsign(fmt.Sprintf("AAL%d", 100+i))
		ctx.Client.State.Tracks[cs] = &sim.Track{
			RadarTrack: av.RadarTrack{ADSBCallsign: cs},
			FlightPlan: &sim.FlightPlan{ACID: sim.ACID(cs), CID: fmt.Sprint(100 + i)},
		}
		many = append(many, fmt.Sprint(100+i))
	}

	var p quFLIDsParser
	for _, tc := range []struct {
		text string
		want []av.ADSBCallsign // nil if not matched
		err  error
	}{
		{"100/AAL101", []av.ADSBCallsign{"AAL100", "AAL101"}, nil},
		{"/100/101", []av.ADSBCallsign{"AAL100", "AAL101"}, nil},
		{strings.Join(many[:15], "/"), util.MapSlice(many[:15], func(cid string) av.ADSBCallsign {
			return av.ADSBCallsign("AAL" + cid)
		}), nil},
		{strings.Join(many, "/"), nil, ErrCommandFormat},
		{"100/999", nil, ErrIllegalACID},
		{"100", nil, nil},
		{"/100", nil, nil},
		{"100//101", nil, nil},
		{"100/" + locationSymbol, nil, nil},
	} {
		v, _, ok, err := p.Parse(nil, ctx, &CommandInput{}, tc.text)
		if err != tc.err || ok != (tc.want != nil || tc.err != nil) {
			t.Errorf("%q: matched %v, error %v; want %v, %v", tc.text, ok, err, tc.want != nil, tc.err)
			continue
		}
		if tc.want == nil {
			continue
		}
		got := util.MapSlice(v.([]*sim.Track), func(trk *sim.Track) av.ADSBCallsign { return trk.ADSBCallsign })
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %v, want %v", tc.text, got, tc.want)
		}
	}
}

// A trackball pick in a QU reroute stands for the closest fix within 2nm,
// else the closest airport within 2nm, else its latitude and longitude. The
// points are in the South Atlantic, far from the database's fixes and
// airports.
func TestRoutePickFix(t *testing.T) {
	db.InitDB()
	ctx := &scope.Context{Client: &client.ControlClient{}}
	fix := math.Point2LL{-30, -40}
	ctx.Client.State.Fixes = map[string]math.Point2LL{"BRAVO": fix, "CHRLY": math.Offset2LL(fix, 90, 1.5),
		"_BRAVO_OUT": math.Offset2LL(fix, 180, 2)}
	ctx.Client.State.Airports = map[av.ICAOAirportCode]*av.Airport{
		"KZZZ": {Location: math.Offset2LL(fix, 270, 2.5)},
	}
	for _, tc := range []struct {
		p    math.Point2LL
		want string
	}{
		{math.Offset2LL(fix, 0, 1.9), "BRAVO"},
		{math.Offset2LL(fix, 90, 1), "CHRLY"},             // the closer fix
		{math.Offset2LL(fix, 270, 1.9), "BRAVO"},          // a fix before a closer airport
		{math.Offset2LL(fix, 270, 4.3), "KZZZ"},           // no fix within 2nm
		{math.Offset2LL(fix, 180, 2.4), "4002S/03000W"},   // nothing within 2nm but a scenario point
		{math.Point2LL{-30.999, -40.999}, "4100S/03100W"}, // minutes rounded
	} {
		if got := routePickFix(ctx, tc.p); got != tc.want {
			t.Errorf("pick at %v: got %q, want %q", tc.p, got, tc.want)
		}
	}
}

// Free text has one form whether a scenario entered it or the controller
// typed it, so that heading and speed entries recognize it to replace it.
func TestQSFreeText(t *testing.T) {
	var p hsfTextParser
	v, rest, ok, err := p.Parse(nil, nil, &CommandInput{}, formatInput("`EXPEDITE AAL123"))
	if !ok || err != nil || v != "EXPEDITE" || rest != " AAL123" {
		t.Errorf("`EXPEDITE AAL123: got %v %q %v %v, want EXPEDITE", v, rest, ok, err)
	}

	for _, c := range []struct {
		scratchpad, text string
	}{
		{sim.QSFreeTextIndicator + "EXPEDITE", "EXPEDITE"},
		{"250", ""},
		{"", ""},
	} {
		if isQSFreeText(c.scratchpad) != (c.text != "") || stripQSFreeTextIndicator(c.scratchpad) != c.text {
			t.Errorf("%q: got free text %v %q, want %q", c.scratchpad, isQSFreeText(c.scratchpad),
				stripQSFreeTextIndicator(c.scratchpad), c.text)
		}
	}
}

// A FLID may be preceded by a slash, as Appendix B shows for every command.
func TestTrackParserSlashedFLID(t *testing.T) {
	ctx := &scope.Context{Client: &client.ControlClient{}}
	ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{
		"AAL123": {
			RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123"},
			FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123", AssignedSquawk: 0o2301},
		},
	}

	var p trackParser
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{"/123", true},
		{"/AAL123", true},
		{"123", true},
		{"//123", false},
		{"/124", false},
	} {
		v, _, ok, err := p.Parse(nil, ctx, &CommandInput{}, tc.text)
		if err != nil || ok != tc.ok || (ok && v.(*sim.Track).ADSBCallsign != "AAL123") {
			t.Errorf("%q: got %v %v %v, want matched %v", tc.text, v, ok, err, tc.ok)
		}
	}

	InitCommands()
	ep := &Scope{prefSet: &PreferenceSet{Current: *makeDefaultPreferences()},
		TrackState: map[av.ADSBCallsign]*TrackState{"AAL123": {}}}
	if _, err, _ := ep.tryExecuteUserCommand(ctx, "QP J /123", nil, nil); err != nil || !ep.TrackState["AAL123"].DisplayJRing {
		t.Errorf("QP J /123: got J ring %v, error %v", ep.TrackState["AAL123"].DisplayJRing, err)
	}
}

// QS takes a Mach speed with or without its decimal point (11.1.1.1), and a
// heading and a speed together, as in QS 330/81 (Appendix B).
func TestQSHeadingAndSpeed(t *testing.T) {
	var sp hsfSpeedParser
	for _, text := range []string{"/M.61 AAL123", "/M61 AAL123"} {
		if v, rest, ok, err := sp.Parse(nil, nil, &CommandInput{}, text); !ok || err != nil || v != "M61" || rest != " AAL123" {
			t.Errorf("%q: got %v %q %v %v, want M61", text, v, rest, ok, err)
		}
	}

	// Speeds are stored in the form of the speed commands, which take + and
	// -; Mach has two digits.
	for _, tc := range []struct{ text, want string }{
		{"/250+ AAL123", "S250+"},
		{"/250- AAL123", "S250-"},
		{"/78+ AAL123", "M78+"},
		{"/M78- AAL123", "M78-"},
		{"/M750 AAL123", ""},
		{"/M.750 AAL123", ""},
	} {
		v, _, ok, err := sp.Parse(nil, nil, &CommandInput{}, tc.text)
		if tc.want == "" {
			if !ok || err == nil {
				t.Errorf("%q: got %v %v %v, want an error", tc.text, v, ok, err)
			}
		} else if !ok || err != nil || v != tc.want {
			t.Errorf("%q: got %v %v %v, want %s", tc.text, v, ok, err, tc.want)
		}
	}

	var hp hsfHeadingParser
	for _, tc := range []struct {
		text, heading, rest string
	}{
		{"330/81 AAL123", "330", "/81 AAL123"},
		{"330 AAL123", "330", " AAL123"},
		{"/330 AAL123", "", ""},
		{"*/ AAL123", "", ""},
	} {
		v, rest, ok, err := hp.Parse(nil, nil, &CommandInput{}, tc.text)
		if err != nil || ok != (tc.heading != "") || (ok && (v != tc.heading || rest != tc.rest)) {
			t.Errorf("%q: got %v %q %v %v, want %q %q", tc.text, v, rest, ok, err, tc.heading, tc.rest)
		}
	}
}

// QB names flight plans by CID or ACID, slashed or not, whether or not they
// are associated, or by clicking an associated track. A beacon code is not
// a QB flight; QB with codes is the CODE view entry.
func TestFlightPlanListParser(t *testing.T) {
	aal := &sim.FlightPlan{ACID: "AAL123", CID: "123", AssignedSquawk: 0o2301}
	ual := &sim.FlightPlan{ACID: "UAL345", CID: "345", AssignedSquawk: 0o2302}
	ctx := &scope.Context{Client: &client.ControlClient{}}
	ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{
		"AAL123": {RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123"}, FlightPlan: aal},
		"N123AB": {RadarTrack: av.RadarTrack{ADSBCallsign: "N123AB"}},
	}
	ctx.Client.State.UnassociatedFlightPlans = []*sim.FlightPlan{ual}

	var p flightPlanListParser
	for _, tc := range []struct {
		text  string
		input *CommandInput
		want  []*sim.FlightPlan // nil if the text doesn't name flight plans
	}{
		{"AAL123", &CommandInput{}, []*sim.FlightPlan{aal}},
		{"/123", &CommandInput{}, []*sim.FlightPlan{aal}},
		{"UAL345", &CommandInput{}, []*sim.FlightPlan{ual}},
		{"345", &CommandInput{}, []*sim.FlightPlan{ual}},
		{"123/UAL345", &CommandInput{}, []*sim.FlightPlan{aal, ual}},
		{"/OK AAL123", &CommandInput{}, nil},
		{"2301", &CommandInput{}, nil},
		{"N123AB", &CommandInput{}, nil},
		{"w", &CommandInput{mousePositions: []math.Point2LL{{-73, 40}}, trackCallsigns: []av.ADSBCallsign{"AAL123"}},
			[]*sim.FlightPlan{aal}},
		{"w", &CommandInput{mousePositions: []math.Point2LL{{-73, 40}}, trackCallsigns: []av.ADSBCallsign{"N123AB"}},
			nil},
	} {
		v, _, ok, err := p.Parse(nil, ctx, tc.input, tc.text)
		if tc.want == nil {
			if ok && err == nil {
				t.Errorf("%q: parsed %v", tc.text, v)
			}
		} else if !ok || err != nil || !slices.Equal(v.([]*sim.FlightPlan), tc.want) {
			t.Errorf("%q: got %v %v %v, want %v", tc.text, v, ok, err, tc.want)
		}
	}
}

// QB takes a single-letter equipment suffix before its flights, as in
// QB A UAL545.
func TestEquipmentSuffixParser(t *testing.T) {
	var p equipmentSuffixParser
	for _, tc := range []struct {
		text, want string
		ok         bool
	}{
		{"A UAL545", "A", true},
		{"L 362", "L", true},
		{"0 UAL135", "", false},
		{"AB UAL135", "", false},
		{"UAL545", "", false},
	} {
		v, rest, ok, err := p.Parse(nil, nil, &CommandInput{}, tc.text)
		if ok != tc.ok || err != nil || (ok && (v != tc.want || rest == tc.text)) {
			t.Errorf("%q: got %v %q %v %v, want %q %v", tc.text, v, rest, ok, err, tc.want, tc.ok)
		}
	}
}

// QZ takes the VFR and VFR-on-top altitude forms.
func TestAltVFRParser(t *testing.T) {
	var p altVFRParser
	for _, tc := range []struct {
		text string
		want *altitudeEntry
	}{
		{"VFR AAL123", &altitudeEntry{qualifier: sim.VFRAltitude}},
		{"VFR/105 AAL123", &altitudeEntry{altitude: 10500, qualifier: sim.VFRAltitude}},
		{"OTP AAL123", &altitudeEntry{qualifier: sim.OTPAltitude}},
		{"OTP/105 AAL123", &altitudeEntry{altitude: 10500, qualifier: sim.OTPAltitude}},
		{"ABV/170 AAL123", nil},
		{"350 AAL123", nil},
	} {
		v, rest, ok, err := p.Parse(nil, nil, &CommandInput{}, tc.text)
		if tc.want == nil {
			if ok {
				t.Errorf("%q: parsed %v", tc.text, v)
			}
		} else if !ok || err != nil || v != *tc.want || rest != " AAL123" {
			t.Errorf("%q: got %v %q %v %v, want %v", tc.text, v, rest, ok, err, *tc.want)
		}
	}

	// The altitude has exactly three digits.
	for _, text := range []string{"VFR/95 AAL123", "OTP/1050 AAL123", "VFR/ AAL123"} {
		if _, _, ok, err := p.Parse(nil, nil, &CommandInput{}, text); !ok || err == nil {
			t.Errorf("%q: got ok %v, error %v; want a format error", text, ok, err)
		}
	}
}

// A pick on a track and then a CID reroutes the CID's flight to the pick, even
// for a CID that reads as a count of minutes, like 045.
func TestQUPickOnTrackThenCID(t *testing.T) {
	db.InitDB()
	ctx := &scope.Context{Client: &client.ControlClient{}}
	ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{
		"AAL123": {
			RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123"},
			FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "045"},
		},
		"UAL456": {
			RadarTrack: av.RadarTrack{ADSBCallsign: "UAL456"},
			FlightPlan: &sim.FlightPlan{ACID: "UAL456", CID: "456"},
		},
	}

	var got string
	showRoute := func(ep *Scope, ctx *scope.Context, minutes int, trk *sim.Track) error {
		got = fmt.Sprintf("%s for %d minutes", trk.ADSBCallsign, minutes)
		return nil
	}
	cmds := []userCommand{
		makeUserCommand("QU [MINUTES] [TRACK]", showRoute),
		makeUserCommand("QU [TRACK] [MINUTES]", showRoute),
		makeUserCommand("QU [FIXES_AND_TRACK]", func(ep *Scope, ctx *scope.Context, ft fixesAndTrack) error {
			got = fmt.Sprintf("%s via %v", ft.trk.ADSBCallsign, ft.fixes)
			return nil
		}),
	}
	for _, tc := range []struct{ text, want string }{
		{"QU " + locationSymbol + " 045", "AAL123 via [4000N/07300W]"},
		{"QU " + locationSymbol + " 45", "UAL456 for 45 minutes"},
	} {
		got = ""
		input := &CommandInput{text: tc.text, mousePositions: []math.Point2LL{{-73, 40}},
			trackCallsigns: []av.ADSBCallsign{"UAL456"}}
		if _, err, _ := (&Scope{}).dispatchCommand(ctx, cmds, input); err != nil || got != tc.want {
			t.Errorf("%q: got %q, error %v; want %q", tc.text, got, err, tc.want)
		}
	}
}
