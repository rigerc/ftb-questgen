// Package gates implements the offline lint rules R1–R13 for FTB Quests
// books (M2 of PLAN.md). It is a library — the `lint` subcommand wiring is
// later — and its Finding type is shared with internal/layout (M3), whose
// geometry rules continue the same numbering (L1, L2, …).
//
// The rules are ported as REFERENCE BEHAVIOR of the Python skill's
// scripts/snbt_lint.py (the parity oracle), read as reference and never
// ported as code (PLAN.md §0, §13). Each rule's doc comment names the Python
// function it mirrors, so parity drift is traceable, and the parity tests
// reproduce the Python findings on the same fixtures.
//
// Two layers:
//
//   - Structural rules (R1–R6, R8, R10, R11) read the parsed document model
//     from internal/book — the "parse SNBT, never regex it" rule (AGENTS.md
//     #2). The Python script compensates for its regex parser with line-window
//     heuristics (image proximity, type peeking); the document model makes
//     those exact, and the deltas are documented per rule.
//   - Lexical audits (R7, R9, R13, R15) scan the re-emitted file text
//     (Chapter.Bytes / LangFile.Bytes / Book.DataBytes — byte-identical to
//     the source per the M1 acceptance) with the Python script's own
//     patterns, because those rules are about text layout, not structure.
//     They are audits of finished text, not SNBT parsers.
//
// R12 was dropped upstream (the upconverter no longer produces the inline
// duplicate it checked), as in the Python script; R14–R20 landed in M6
// (internal/gates/m6.go).
package gates

import "fmt"

// Rule identifies a lint rule. Empty for non-rule errors (e.g. a book with
// no chapters at all).
type Rule string

// The M2 rule ids, as numbered by the Python skill (R12 was dropped there).
const (
	R1  Rule = "R1"  // object ids are 16 uppercase hex chars
	R2  Rule = "R2"  // dependencies resolve inside the book
	R3  Rule = "R3"  // lang titles exist (warn) / are non-blank (hard)
	R4  Rule = "R4"  // chapter filename field matches the file; chapter id sane
	R5  Rule = "R5"  // task/reward types are unprefixed
	R6  Rule = "R6"  // dependency graph is acyclic
	R7  Rule = "R7"  // no comma-separated same-level fields
	R8  Rule = "R8"  // reward table references resolve
	R9  Rule = "R9"  // no id-templating residue; TODO: prose placeholders ride the same rule (WARN)
	R10 Rule = "R10" // lang keys reference objects that exist (warn)
	R11 Rule = "R11" // chapter groups exist in chapter_groups.snbt
	R13 Rule = "R13" // every id is < 2^63 (hard — ids are regenerated otherwise)
	R14 Rule = "R14" // task/reward types are known and carry their required fields
	R15 Rule = "R15" // data.snbt top-level fields are well-formed
	R16 Rule = "R16" // custom rewards ↔ KubeJS customReward handlers (warn)
	R17 Rule = "R17" // lang color codes are valid (warn)
	R18 Rule = "R18" // chapter groups have titles (lang key, or inline in inline-style books)
	R19 Rule = "R19" // crate-named reward tables carry a rarity word (warn)
	R20 Rule = "R20" // silent task types: stage hard (rewritten to "custom"), location warn
)

// Severity says whether a finding blocks (Hard) or only warns (Warn).
type Severity int

const (
	// Hard fails the lint (non-zero exit) — the game would misbehave.
	Hard Severity = iota
	// Warn is advisory; --strict (a later milestone) promotes warn rules.
	Warn
)

func (s Severity) String() string {
	if s == Warn {
		return "WARN"
	}
	return "hard"
}

// Finding is one lint (or layout) finding. File is the location label the
// Python oracle prints — a chapter or table filename ("welcome.snbt"),
// "lang" for lang-file findings that the Python script labels that way, or
// "" for book-wide findings (R6 cycles). Line is 1-based and 0 where the
// Python finding has no line number. Subjects are the ids the finding is
// about, sorted and distinct, for machine consumption (M3's layout checks
// name both ids of an overlap).
type Finding struct {
	Rule     Rule
	Severity Severity
	File     string
	Line     int
	Message  string
	Subjects []string
}

// String renders the finding in the Python oracle's textual format:
// "WARN <file>:<line>: <message> (R13)" / "<file>: <message> (R2)".
func (f Finding) String() string {
	s := ""
	if f.Severity == Warn {
		s += "WARN "
	}
	if f.File != "" {
		if f.Line > 0 {
			s += fmt.Sprintf("%s:%d: ", f.File, f.Line)
		} else {
			s += f.File + ": "
		}
	}
	s += f.Message
	if f.Rule != "" {
		s += " (" + string(f.Rule) + ")"
	}
	return s
}

// HardFindings returns the Hard findings, in order — what a non-strict
// consumer needs. BlockingFindings is the general form.
func HardFindings(findings []Finding) []Finding {
	return BlockingFindings(findings, false)
}

// BlockingFindings returns the findings that fail the lint under the given
// strict mode. Without --strict those are the Hard findings alone; with
// --strict every finding blocks — the Python oracle's
// `hard = [f for f in findings if strict or not f.startswith("WARN ")]`,
// i.e. strict promotes all warn rules (R3-missing, R9-TODO, R10,
// R11-default-group, R14-unknown, R15-unknown-key, R16, R17, R19,
// R20-location, and the layout warns such as L4) to exit-blocking. The
// findings themselves are unchanged — severity is a property of the rule,
// strictness of the run.
func BlockingFindings(findings []Finding, strict bool) []Finding {
	if strict {
		return findings
	}
	var out []Finding
	for _, f := range findings {
		if f.Severity == Hard {
			out = append(out, f)
		}
	}
	return out
}
