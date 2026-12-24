// cmd/vice/ui_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AllenDang/cimgui-go/imgui"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/gui"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/platform/audio"
	"github.com/mmp/vice/sim"
)

func TestMicMonitor(t *testing.T) {
	tone := func(n int, amplitude int16) []int16 {
		s := make([]int16, n)
		for i := range s {
			s[i] = amplitude
			if i/8%2 == 1 {
				s[i] = -amplitude
			}
		}
		return s
	}
	const second = audio.InputSampleRate
	recordings := map[rune][]int16{
		'0': tone(2*second, 0),
		'b': tone(2*second, 20),
		's': slices.Concat(tone(second/2, 20), tone(second, 2000), tone(second/2, 20)),
		'.': tone(second/4, 0), // a tap of the key
	}

	for _, tc := range []struct {
		name          string
		transmissions string // '|' changes the microphone
		warnings      []int  // indices in transmissions
	}{
		{"working", "ssssss", nil},
		{"no sound", "00", []int{1}},
		{"only background", "bbb", []int{2}},
		{"background, then no sound", "bb0", []int{2}},
		{"speech in between", "0sbbs0", nil},
		{"taps do not count", "0...0", []int{4}},
		{"only taps", "......", nil},
		{"warns once", "000000", []int{1}},
		{"warns again after speech", "00s00", []int{1, 4}},
		{"warns again for another microphone", "00|00", []int{1, 4}},
		{"changed in time", "0|0s", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m micMonitor
			mic := "a"
			var warnings []int
			for i, c := range tc.transmissions {
				if c == '|' {
					mic = "b"
				} else if _, warn := m.add(mic, recordings[c]); warn {
					warnings = append(warnings, i)
				}
			}
			if !slices.Equal(warnings, tc.warnings) {
				t.Errorf("got warnings at %v, expected %v", warnings, tc.warnings)
			}
		})
	}
}

type unscaledPlatform struct{ platform.Platform }

func (unscaledPlatform) DPIScale() float32 { return 1 }

// A new sim of the same facility brings the same brief text and a lower
// generation index, and the brief shows the new position's sections.
func TestNewSimRereadsBrief(t *testing.T) {
	// Headless imgui. The context is never destroyed: after gui.InitFonts,
	// DestroyContext kills the test process.
	imgui.CreateContext()
	io := imgui.CurrentIO()
	io.SetIniFilename("")
	io.SetDisplaySize(imgui.Vec2{X: 1200, Y: 900})
	io.SetDeltaTime(1.0 / 60)
	// Without this flag, NewFrame asserts that the font atlas was built beforehand.
	io.SetBackendFlags(io.BackendFlags() | imgui.BackendFlagsRendererHasTextures)
	gui.InitFonts(1, nil)

	const md = "::: if tcp:20\nDresden text.\n::: endif tcp:20\n" +
		"::: if tcp:21\nWindsor text.\n::: endif tcp:21\n"
	dir := t.TempDir()
	// Draws the brief for a sim where tcw is signed in and returns the text imgui logged.
	draw := func(tcw string, generation int) string {
		var state client.SimState
		state.UserTCW = sim.TCW(tcw)
		state.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{sim.TCW(tcw): {PrimaryTCP: sim.TCP(tcw)}}
		state.GenerationIndex = generation

		logPath := filepath.Join(dir, tcw+".txt")
		imgui.NewFrame()
		imgui.Begin("brief")
		imgui.LogToFileV(-1, logPath)
		ui.brief.Draw(md, unscaledPlatform{}, 13, &state, nil, nil)
		imgui.LogFinish()
		imgui.End()
		imgui.EndFrame()
		text, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}

	if text := draw("20", 500); !strings.Contains(text, "Dresden") {
		t.Fatalf("sim for 20: brief drew %q, expected Dresden's section", text)
	}
	uiResetControlClient(nil, &Config{}, nil, nil)
	if text := draw("21", 3); strings.Contains(text, "Dresden") || !strings.Contains(text, "Windsor") {
		t.Errorf("new sim for 21: brief drew %q, expected Windsor's section only", text)
	}
}
