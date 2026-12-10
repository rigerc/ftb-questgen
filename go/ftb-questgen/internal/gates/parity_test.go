package gates

import (
	"fmt"
	"strings"
	"testing"

	"ftb-questgen/internal/book"
)

// The oracle runs in Python: `python3 skill/scripts/snbt_lint.py <book>`.
// Every expectation below was produced by that command on the same fixtures
// this repo pins under testdata/books (see PROVENANCE.md). Parity is
// asserted on the finding sets (rule, severity, file, message, subjects) —
// the Python script iterates hash sets, so its finding ORDER varies.

func loadFixture(t *testing.T, rel string) *book.Book {
	t.Helper()
	b, err := book.Load("../../testdata/" + rel)
	if err != nil {
		t.Fatalf("book.Load(%s): %v", rel, err)
	}
	return b
}

// sig renders a finding for set comparison.
func sig(f Finding) string {
	return fmt.Sprintf("%s|%s|%s|%d|%s|%s",
		f.Rule, f.Severity, f.File, f.Line, f.Message, strings.Join(f.Subjects, ","))
}

func sigs(fs []Finding) []string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		out = append(out, sig(f))
	}
	return out
}

func assertSigs(t *testing.T, want []string, got []Finding) {
	t.Helper()
	gotSigs := sigs(got)
	if strings.Join(want, "\n") == strings.Join(gotSigs, "\n") {
		return
	}
	t.Fatalf("findings differ\n want:\n  %s\ngot:\n  %s",
		strings.Join(want, "\n  "), strings.Join(gotSigs, "\n  "))
}

// TestParityCleanBooks: the Python oracle reports zero findings on
// testdata/books/host-crlf and testdata/books/merged (the merged book's
// known stray-comma lang defect is preserved verbatim by the parser and, as
// in the Python script, R7 does not scan lang files); the Go lint must agree
// exactly.
func TestParityCleanBooks(t *testing.T) {
	for _, rel := range []string{"books/host-crlf", "books/merged"} {
		t.Run(rel, func(t *testing.T) {
			got := LintBook(loadFixture(t, rel))
			if len(got) != 0 {
				t.Fatalf("expected 0 findings, got:\n  %s", strings.Join(sigs(got), "\n  "))
			}
		})
	}
}

// TestParityInlineBook: the Python oracle on testdata/books/inline prints
// exactly four findings, all warnings (an inline-style book keeps its titles
// in the chapter; R3 and R11 are lang-only checks and warn):
//
//	WARN chapters/2A2A2A2A2A2A2A2A.snbt: missing lang key chapter.2A2A2A2A2A2A2A2A.title (R3)
//	WARN lang: missing quest.2B2B2B2B2B2B2B2B.title (R3)
//	WARN lang: missing quest.2B2B2B2B2B2B2B2C.title (R3)
//	WARN basics.snbt: no `group:` field (default group) (R11)
//
// The chapter-title finding's Python label embeds the chapter ID as the file
// name ("chapters/2A….snbt"); the Go Finding carries the real chapter file
// ("basics.snbt") instead — the one deliberate label difference.
func TestParityInlineBook(t *testing.T) {
	got := LintBook(loadFixture(t, "books/inline"))
	assertSigs(t, []string{
		"R3|WARN|basics.snbt|0|missing lang key chapter.2A2A2A2A2A2A2A2A.title|2A2A2A2A2A2A2A2A",
		"R3|WARN|lang|0|missing quest.2B2B2B2B2B2B2B2B.title|2B2B2B2B2B2B2B2B",
		"R3|WARN|lang|0|missing quest.2B2B2B2B2B2B2B2C.title|2B2B2B2B2B2B2B2C",
		"R11|WARN|basics.snbt|0|no `group:` field (default group)|",
	}, got)
}

// TestParityDonorBook documents the one known divergence. The Python oracle
// on testdata/books/donor prints 2 hard + 3 warnings:
//
//	mod_chapter.snbt: dependency 151319FC99A91516 target not found in book (R2)     <- real defect
//	mod_chapter.snbt: dependency 1A1A1A1A1A1A1AA1 target not found in book (R2)    <- false positive
//	WARN lang: quest.1A1A1A1A1A1A1AA1 matches no object in the book (R10)  (x2)    <- false positives
//	WARN lang: quest.151319FC99A91516 matches no object in the book (R10)          <- real defect
//
// The three false positives come from the Python collect_ids line-window
// heuristics: the donor's decorative image block sits 6 lines above quest
// 1A1A1A1A1A1A1AA1, so the ±7-line `image:`-proximity window drops the
// quest's own id from the known set. The document model excludes exactly the
// ids inside `images:` entries, so the quest id is known and those three
// findings do not exist here. The genuinely missing external dependency
// (151319FC99A91516 — an id from another donor book, kept in lang) is
// flagged by both, identically.
func TestParityDonorBook(t *testing.T) {
	got := LintBook(loadFixture(t, "books/donor"))
	assertSigs(t, []string{
		"R2|hard|mod_chapter.snbt|0|dependency 151319FC99A91516 target not found in book|151319FC99A91516",
		"R10|WARN|lang|0|quest.151319FC99A91516 matches no object in the book|151319FC99A91516",
	}, got)
}

// TestFindingString pins the rendered form the Python-parity CLI will print.
func TestFindingString(t *testing.T) {
	cases := []struct {
		f    Finding
		want string
	}{
		{
			Finding{Rule: R2, Severity: Hard, File: "welcome.snbt",
				Message: "dependency 1D1D1D1D1D1D1D1D target not found in book"},
			"welcome.snbt: dependency 1D1D1D1D1D1D1D1D target not found in book (R2)",
		},
		{
			Finding{Rule: R13, Severity: Hard, File: "welcome.snbt", Line: 4,
				Message: "id 93DF3A1D114E8021 is >= 2^63 — FTB Quests will discard and regenerate it on load"},
			"welcome.snbt:4: id 93DF3A1D114E8021 is >= 2^63 — FTB Quests will discard and regenerate it on load (R13)",
		},
		{
			Finding{Rule: R10, Severity: Warn, File: "lang",
				Message: "quest.151319FC99A91516 matches no object in the book"},
			"WARN lang: quest.151319FC99A91516 matches no object in the book (R10)",
		},
		{
			Finding{Rule: R6, Severity: Hard,
				Message: "dependency cycle: a -> b -> a"},
			"dependency cycle: a -> b -> a (R6)",
		},
		{
			Finding{Severity: Hard, Message: "no chapter files under /tmp/book/chapters"},
			"no chapter files under /tmp/book/chapters",
		},
	}
	for _, tc := range cases {
		if got := tc.f.String(); got != tc.want {
			t.Errorf("String() = %q, want %q", got, tc.want)
		}
	}
}

// TestDeterministicOrder: linting the same book twice yields identical
// output (AGENTS.md #5 — no map-order findings).
func TestDeterministicOrder(t *testing.T) {
	for _, rel := range []string{"books/inline", "books/donor"} {
		b := loadFixture(t, rel)
		first := sigs(LintBook(b))
		for i := 0; i < 5; i++ {
			again := sigs(LintBook(b))
			if strings.Join(first, "\n") != strings.Join(again, "\n") {
				t.Fatalf("%s: lint order is not deterministic\n first: %s\n again: %s",
					rel, strings.Join(first, "\n  "), strings.Join(again, "\n  "))
			}
		}
	}
}
