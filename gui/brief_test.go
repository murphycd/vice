// gui/brief_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package gui

import (
	"testing"

	"github.com/mmp/vice/brief"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
)

// A code span in a table cell or heading comes out once, with its backticks.
func TestExtractTextCodeSpan(t *testing.T) {
	md := "## Climb via `LIDDS4`\n\n" +
		"| Gate | SID |\n" +
		"|---|---|\n" +
		"| LIDDS | `LIDDS4` then *direct* |\n"
	parsed := brief.ParseMarkdown([]byte(md), brief.ParseOptions{})

	var got []string
	_ = ast.Walk(parsed.AST(), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.(type) {
		case *ast.Heading, *extast.TableCell:
			got = append(got, extractText(n, parsed.Source()))
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})

	want := []string{"Climb via `LIDDS4`", "Gate", "SID", "LIDDS", "`LIDDS4` then *direct*"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("text %d: got %q, want %q", i, got[i], want[i])
		}
	}
}
