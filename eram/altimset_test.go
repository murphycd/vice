// eram/altimset_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"slices"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/wx"
)

func TestAdaptedAltimSetStations(t *testing.T) {
	codes := func(s ...string) []av.ICAOAirportCode {
		var c []av.ICAOAirportCode
		for _, ap := range s {
			c = append(c, av.ICAOAirportCode(ap))
		}
		return c
	}

	var ss client.SimState
	ss.FacilityAdaptation.Positions = map[sim.ControlPosition]*sim.PositionAdaptation{
		"20": {Altimeters: codes("KDTW", "CYQG", "KMTC", "CYXU", "KERI", "KCLE")},
		"21": {Altimeters: codes("KDTW", "CYQG", "KMTC", "KERI", "KCLE")},
		"27": {},
	}
	ss.FacilityAdaptation.Areas = map[string]*sim.AreaAdaptation{
		"2": {Altimeters: codes("KDTW", "KCLE")},
	}
	ss.Controllers = map[sim.ControlPosition]*av.Controller{
		"20": {Area: "2"}, "21": {Area: "2"}, "27": {Area: "2"}, "26": {},
	}

	for _, tc := range []struct {
		primary     sim.TCP
		secondaries []sim.TCP
		want        []av.ICAOAirportCode
	}{
		{"20", nil, codes("KDTW", "CYQG", "KMTC", "CYXU", "KERI", "KCLE")},
		{"21", nil, codes("KDTW", "CYQG", "KMTC", "KERI", "KCLE")},
		// 20's YXU goes where 20's own list has it, not at the end.
		{"21", []sim.TCP{"20"}, codes("KDTW", "CYQG", "KMTC", "CYXU", "KERI", "KCLE")},
		{"20", []sim.TCP{"21"}, codes("KDTW", "CYQG", "KMTC", "CYXU", "KERI", "KCLE")},
		// A position with no list of its own takes its area's.
		{"27", nil, codes("KDTW", "KCLE")},
		// But not when a position it holds has one.
		{"27", []sim.TCP{"21"}, codes("KDTW", "CYQG", "KMTC", "KERI", "KCLE")},
		// Nothing adapted: an empty ALTIM SET, as before.
		{"26", nil, nil},
	} {
		cons := &sim.TCPConsolidation{PrimaryTCP: tc.primary}
		for _, s := range tc.secondaries {
			cons.SecondaryTCPs = append(cons.SecondaryTCPs, sim.SecondaryTCP{TCP: s})
		}
		ss.UserTCW = sim.TCW(tc.primary)
		ss.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{ss.UserTCW: cons}
		if got := adaptedAltimSetStations(&ss); !slices.Equal(got, tc.want) {
			t.Errorf("%s+%v: got %q, want %q", tc.primary, tc.secondaries, got, tc.want)
		}
	}
}

func TestMergeStationLists(t *testing.T) {
	got := mergeStationLists(
		[]av.ICAOAirportCode{"KDTW", "KERI", "KCLE"},
		[]av.ICAOAirportCode{"CYXU", "KDTW", "KLAN", "KCLE", "KFDY"},
	)
	want := []av.ICAOAirportCode{"CYXU", "KDTW", "KLAN", "KERI", "KCLE", "KFDY"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

type metarRequests []av.ICAOAirportCode

func (r *metarRequests) AddMETARAirport(icao av.ICAOAirportCode) { *r = append(*r, icao) }

// An adapted station that is not one of the scenario's airports gets no
// METAR unless the scope asks for it.
func TestRequestMissingMETAR(t *testing.T) {
	metar := map[av.ICAOAirportCode]wx.METAR{"KDTW": {}, "KCLE": {}}
	var got metarRequests
	requestMissingMETAR(&got, metar, []av.ICAOAirportCode{"KDTW", "CYQG", "KMTC", "KCLE"})
	if want := (metarRequests{"CYQG", "KMTC"}); !slices.Equal(got, want) {
		t.Errorf("requested %q, want %q", got, want)
	}
}
