package layout

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/gates"
)

// The oracle runs in Python: the canonical skill copy of layout_check.py
// (/…/minecraft/.agnostic-ai/skills/questgen/scripts/layout_check.py — the
// one with the FUQ L9/L10 rules; the worktree snapshot predates them). Every
// expectation below was produced by that command on the same fixtures this
// repo pins (see testdata/PROVENANCE.md, oracle runs on 2026-12-10).
// Findings are asserted in the oracle's order, which is deterministic here
// (file order throughout — unlike snbt_lint.py, layout_check.py does not
// iterate hash sets for its per-chapter findings).

func sig(f gates.Finding) string {
	return fmt.Sprintf("%s|%s|%s|%d|%s|%s",
		f.Rule, f.Severity, f.File, f.Line, f.Message, strings.Join(f.Subjects, ","))
}

func sigs(fs []gates.Finding) []string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		out = append(out, sig(f))
	}
	return out
}

// loadLayoutFixture wraps one testdata/layout/<name>.snbt chapter file in a
// minimal book dir (chapters/ only — the layout gate is per chapter) and
// loads it.
func loadLayoutFixture(t *testing.T, name string) *book.Book {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("..", "..", "testdata", "layout", name+".snbt"))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "chapters"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "chapters", name+".snbt"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := book.Load(dir)
	if err != nil {
		t.Fatalf("book.Load(%s): %v", name, err)
	}
	return b
}

func loadBook(t *testing.T, rel string) *book.Book {
	t.Helper()
	b, err := book.Load(filepath.Join("..", "..", "testdata", rel))
	if err != nil {
		t.Fatalf("book.Load(%s): %v", rel, err)
	}
	return b
}

// TestParityRealBooks: the canonical oracle's exact findings on the real
// book fixtures — and, the M3 acceptance, zero HARD findings on all of them
// (the decorative 0,0 image stacks in donor must pass untouched).
func TestParityRealBooks(t *testing.T) {
	cases := []struct {
		book string
		want []string
	}{
		{"books/host-crlf", []string{
			// single quest, no edges: `WARN welcome.snbt: node 1C1C… has no
			// dependency edge in or out (orphan) (L4)`
			"L4|WARN|welcome.snbt|0|node 1C1C1C1C1C1C1C1C has no dependency edge in or out (orphan)|1C1C1C1C1C1C1C1C",
		}},
		{"books/merged", []string{
			"L4|WARN|fixture_mod_progression.snbt|0|node 21B16D5CD628A5E9 has no dependency edge in or out (orphan)|21B16D5CD628A5E9",
			"L4|WARN|welcome.snbt|0|node 1C1C1C1C1C1C1C1C has no dependency edge in or out (orphan)|1C1C1C1C1C1C1C1C",
		}},
		{"books/donor", []string{
			// the decorative image entry (id 2222…) at the quests' own id
			// space is not a node; quest 1A1A1A1A1A1A1AA3 is the only orphan
			"L4|WARN|mod_chapter.snbt|0|node 1A1A1A1A1A1A1AA3 has no dependency edge in or out (orphan)|1A1A1A1A1A1A1AA3",
		}},
		{"books/qbedit-grid", []string{
			// the real hand-made grid is crossing-free; the Clay quest's
			// direct edge to Dust to Dust is implied via Starting Ores
			`L10|WARN|from_nothing.snbt|0|dependency 1B5F2C95282B1E14 -> 1596BF8DD48411AF is already implied by another dependency — the edge draws a line that means nothing|1596BF8DD48411AF,1B5F2C95282B1E14`,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.book, func(t *testing.T) {
			got := CheckBook(loadBook(t, tc.book))
			for _, f := range got {
				if f.Severity == gates.Hard {
					t.Errorf("%s: unexpected HARD finding: %s", tc.book, sig(f))
				}
			}
			if strings.Join(sigs(got), "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("findings differ\n want:\n  %s\ngot:\n  %s",
					strings.Join(tc.want, "\n  "), strings.Join(sigs(got), "\n  "))
			}
		})
	}
}

// TestSyntheticFixtures: one fixture per rule (testdata/layout/, PROVENANCE
// section "layout/ fixtures"); every `want` row is the canonical oracle's
// printed output for that fixture. The hard findings must name BOTH ids of
// the offending pair (the acceptance criterion).
func TestSyntheticFixtures(t *testing.T) {
	cases := []struct {
		name string
		want []string
	}{
		{"touching", nil}, // one grid cell apart == the real books' floor: passes
		{"decor", nil},    // 0,0 image stacks are never nodes: passes
		{"overlap", []string{
			"L1|hard|overlap.snbt|0|nodes 3A00000000000002 and 3A00000000000004 overlap (dx=0.5, dy=0)|3A00000000000002,3A00000000000004",
			"L4|WARN|overlap.snbt|0|node 3A00000000000002 has no dependency edge in or out (orphan)|3A00000000000002",
			"L4|WARN|overlap.snbt|0|node 3A00000000000004 has no dependency edge in or out (orphan)|3A00000000000004",
		}},
		{"stacked", []string{
			"L2|hard|stacked.snbt|0|nodes 3A00000000000012 and 3A00000000000014 share the same x/y|3A00000000000012,3A00000000000014",
			"L4|WARN|stacked.snbt|0|node 3A00000000000012 has no dependency edge in or out (orphan)|3A00000000000012",
			"L4|WARN|stacked.snbt|0|node 3A00000000000014 has no dependency edge in or out (orphan)|3A00000000000014",
		}},
		{"orphan", []string{
			"L4|WARN|orphan.snbt|0|node 3A00000000000026 has no dependency edge in or out (orphan)|3A00000000000026",
		}},
		{"crossing", []string{
			"L4|WARN|crossing.snbt|0|node 3A00000000000066 has no dependency edge in or out (orphan)|3A00000000000066",
			"L9|WARN|crossing.snbt|0|dependency 3A00000000000062 -> 3A00000000000064 passes under an unrelated quest — move one of them|3A00000000000062,3A00000000000064",
		}},
		{"redundant", []string{
			// the redundant edge is the finding; the L9 crossing on the same
			// edge is moot (the oracle `continue`s past it)
			"L10|WARN|redundant.snbt|0|dependency 3A00000000000052 -> 3A00000000000056 is already implied by another dependency — the edge draws a line that means nothing|3A00000000000052,3A00000000000056",
		}},
		{"hidden", []string{
			// same shape as crossing, but default_hide_dependency_lines: true
			// suppresses L9/L10 — nothing is drawn, geometry misleads nobody
			"L4|WARN|hidden.snbt|0|node 3A00000000000076 has no dependency edge in or out (orphan)|3A00000000000076",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckBook(loadLayoutFixture(t, tc.name))
			if strings.Join(sigs(got), "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("findings differ\n want:\n  %s\ngot:\n  %s",
					strings.Join(tc.want, "\n  "), strings.Join(sigs(got), "\n  "))
			}
		})
	}
}

// TestSubjectsNameBothIds: the L1/L2/L9/L10 findings' Subjects carry every id
// the message names — the machine-readable form of "FAIL naming both ids".
func TestSubjectsNameBothIds(t *testing.T) {
	cases := []struct {
		name string
		rule gates.Rule
		want []string
	}{
		{"overlap", L1, []string{"3A00000000000002", "3A00000000000004"}},
		{"stacked", L2, []string{"3A00000000000012", "3A00000000000014"}},
		{"crossing", L9, []string{"3A00000000000062", "3A00000000000064"}},
		{"redundant", L10, []string{"3A00000000000052", "3A00000000000056"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var found bool
			for _, f := range CheckBook(loadLayoutFixture(t, tc.name)) {
				if f.Rule != tc.rule {
					continue
				}
				found = true
				if strings.Join(f.Subjects, ",") != strings.Join(tc.want, ",") {
					t.Errorf("Subjects = %v, want %v", f.Subjects, tc.want)
				}
			}
			if !found {
				t.Fatalf("no %s finding on %s", tc.rule, tc.name)
			}
		})
	}
}

// TestCheckDeterministic: checking the same book twice yields identical
// output (AGENTS.md #5 — no map-order findings).
func TestCheckDeterministic(t *testing.T) {
	for _, rel := range []string{"books/qbedit-grid", "books/donor"} {
		b := loadBook(t, rel)
		first := sigs(CheckBook(b))
		for i := 0; i < 5; i++ {
			again := sigs(CheckBook(b))
			if strings.Join(first, "\n") != strings.Join(again, "\n") {
				t.Fatalf("%s: layout order is not deterministic\n first: %s\n again: %s",
					rel, strings.Join(first, "\n  "), strings.Join(again, "\n  "))
			}
		}
	}
}

// TestNoChaptersFinding: a book with no chapters gets the oracle's one hard
// finding.
func TestNoChaptersFinding(t *testing.T) {
	dir := t.TempDir()
	b, err := book.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := CheckBook(b)
	if len(got) != 1 || got[0].Severity != gates.Hard ||
		!strings.HasPrefix(got[0].Message, "no chapter files under ") {
		t.Fatalf("want the single no-chapters hard finding, got %v", sigs(got))
	}
}
