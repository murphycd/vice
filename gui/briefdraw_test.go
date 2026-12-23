// gui/briefdraw_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package gui

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/AllenDang/cimgui-go/imgui"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/platform"
)

type unscaledPlatform struct{ platform.Platform }

func (unscaledPlatform) DPIScale() float32 { return 1 }

// A % in brief text prints as written wherever the brief draws it.
func TestBriefTextUnformatted(t *testing.T) {
	// Headless imgui. The context is never destroyed: after InitFonts,
	// DestroyContext kills the test process.
	imgui.CreateContext()
	io := imgui.CurrentIO()
	io.SetIniFilename("")
	io.SetDisplaySize(imgui.Vec2{X: 1200, Y: 900})
	io.SetDeltaTime(1.0 / 60)
	// Without this flag, NewFrame asserts that the font atlas was built beforehand.
	io.SetBackendFlags(io.BackendFlags() | imgui.BackendFlagsRendererHasTextures)
	InitFonts(1, nil)

	dir := t.TempDir()
	draws := 0
	// Draws md as a brief and returns the lines imgui logged.
	draw := func(md string) []string {
		draws++
		logPath := filepath.Join(dir, strconv.Itoa(draws)+".txt")
		var b Brief
		imgui.NewFrame()
		imgui.Begin("brief")
		imgui.LogToFileV(-1, logPath)
		b.Draw(md, unscaledPlatform{}, 13, &client.SimState{}, nil, nil)
		imgui.LogFinish()
		imgui.End()
		imgui.EndFrame()
		text, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.ReplaceAll(string(text), "\r\n", "\n"), "\n")
	}

	wide := strings.Repeat(" wide", 40) // wider than the brief, so the table's cells wrap
	for _, tc := range []struct {
		name, md string
		want     string // a whole line, or a table cell
	}{
		{"level 3 heading", "### Heading 50% of 2%%\n", "Heading 50% of 2%%"},
		{"tight list item", "- Item 50% of 2%%\n- Item 2\n", "Item 50% of 2%%"},
		{"table cell", "| A | B |\n|---|---|\n| Cell 50% of 2%% | B |\n", "Cell 50% of 2%%"},
		{"wrapped table cell", "| A | B |\n|---|---|\n| Cell 50% of 2%%" + wide + " | B |\n", "Cell 50% of 2%%" + wide},
		{"map title", "```videomap Map 50% of 2%%\nwidth: 50\n```\n", "Map 50% of 2%%"},
		{"error under a map", "```videomap Map 50% of 2%%\nwidth: 50\n```\n",
			`line 2: videomap block "Map 50% of 2%%": no video map file specified`},
		{"preprocessor error", "::: endif 50% of 2%%\n", `line 1: unexpected endif "50% of 2%%" with no matching if`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := draw(tc.md)
			if !slices.ContainsFunc(lines, func(line string) bool {
				line = strings.TrimSpace(line)
				return line == tc.want || strings.Contains(line, "| "+tc.want+" |")
			}) {
				t.Errorf("drew %q, expected a line or cell %q", lines, tc.want)
			}
		})
	}
}
