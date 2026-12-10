package main

// The lint subcommand: the gates' CLI wiring, which M6 left for M8.
//
//	ftb-questgen lint <book-dir> [--target ftb] [--kubejs DIR] [--strict] [--json]
//	ftb-questgen lint <staging-dir> --target questlog [--items items.json]
//	    [--questlog-loose] [--allow-at-e] [--strict] [--json]
//
// Exit codes: 0 when no blocking findings (§6.8: a clean lint is never
// proof of a loadable book — see M9's verify); 1 on blocking findings or
// errors; 2 on flag misuse. --strict promotes the warn rules to blocking
// (internal/gates.BlockingFindings). The questlog target adds exit 3 for a
// QL5 `quest_complete` cycle: the book can never be completed, and the
// distinct code tells a caller it is a progression problem, not a schema one.

import (
	"flag"
	"fmt"

	"ftb-questgen/internal/gates"
)

func lintCmd(args []string) {
	fs := flag.NewFlagSet("lint", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `lint — offline rules over a book or a Questlog staging tree

Usage:
  ftb-questgen lint <book-dir> [--kubejs DIR] [--strict] [--json]
  ftb-questgen lint <staging-dir> --target questlog [--items items.json]
      [--questlog-loose] [--allow-at-e] [--strict] [--json]

The ftb target runs R1–R20 over an SNBT book. The questlog target runs
QL1–QL10 over the JSON tree build --target questlog writes
(chapters/**.json + quests/**.json).

Findings print in the Python oracle's textual form; --json emits them as a
machine-readable array. Exit 1 when any finding blocks the run (hard
findings always; warns too under --strict). The questlog target exits 3 on a
quest_complete cycle (QL5) — unwinnable, and Questlog will not warn.
`)
		fs.PrintDefaults()
	}
	target := fs.String("target", "ftb", "lint target: ftb (SNBT book) or questlog (JSON staging dir)")
	kubejs := fs.String("kubejs", "", "ftb target: the pack's kubejs directory (R16: custom rewards ↔ customReward handlers)")
	strict := fs.Bool("strict", false, "promote warn findings to blocking")
	asJSON := fs.Bool("json", false, "machine-readable output")
	items := fs.String("items", "", "questlog target: item-id manifest for QL4 (omitted: QL4 reports itself skipped)")
	loose := fs.Bool("questlog-loose", false, "questlog target: allow fields the pinned schema does not know")
	allowAtE := fs.Bool("allow-at-e", false, "questlog target: permit @e selectors in command rewards (QL10)")

	flags, positional := flagsFirst(args, map[string]bool{"kubejs": true, "target": true, "items": true})
	if err := fs.Parse(flags); err != nil {
		exitf(2, "lint: %v", err)
	}
	if len(positional) != 1 {
		fs.Usage()
		exitf(2, "flag misuse")
	}

	switch *target {
	case "ftb":
		lintFTB(positional[0], *kubejs, *strict, *asJSON)
	case "questlog":
		lintQuestlog(positional[0], gates.QuestlogOptions{
			Items:    *items,
			Loose:    *loose,
			AllowAtE: *allowAtE,
		}, *strict, *asJSON)
	default:
		exitf(2, "lint: unknown --target %q (want ftb or questlog)", *target)
	}
}

// lintFTB is the M2/M6/M9 contract, unchanged.
func lintFTB(dir, kubejs string, strict, asJSON bool) {
	findings, err := gates.LintDirWith(dir, gates.LintOptions{KubeJS: kubejs})
	if err != nil {
		exitf(1, "lint: %v", err)
	}

	if asJSON {
		fmt.Print(findingsJSON(findings))
	} else {
		for _, f := range findings {
			fmt.Println(f.String())
		}
	}
	blocked := gates.BlockingFindings(findings, strict)
	if !asJSON {
		fmt.Printf("%d finding(s), %d blocking\n", len(findings), len(blocked))
	}
	if len(blocked) > 0 {
		exitCodeFn(1)
	}
}

// lintQuestlog is QL1–QL10 over a staging directory. Same text/JSON shapes as
// the ftb target — one consumer, one envelope — with two additions: exit 3
// when QL5 found a cycle, and the honesty note the plan requires in the text
// footer.
func lintQuestlog(dir string, opts gates.QuestlogOptions, strict, asJSON bool) {
	findings, err := gates.LintQuestlogDir(dir, opts)
	if err != nil {
		exitf(1, "lint: %v", err)
	}

	if asJSON {
		fmt.Print(findingsJSON(findings))
	} else {
		for _, f := range findings {
			fmt.Println(f.String())
		}
	}
	blocked := gates.BlockingFindings(findings, strict)
	if !asJSON {
		fmt.Printf("%d finding(s), %d blocking\n", len(findings), len(blocked))
		fmt.Print(questlogHonestyNote)
	}
	if len(blocked) == 0 {
		return
	}
	for _, f := range findings {
		if f.Rule == gates.QL5 {
			exitCodeFn(3)
			return
		}
	}
	exitCodeFn(1)
}

// questlogHonestyNote is QUESTLOG-PLAN §5's honesty note, in the footer where
// the plan says it belongs (AGENTS.md #7: a clean lint is not proof).
const questlogHonestyNote = `note: a clean QL lint is weaker proof than the FTB lint+verify pair — Questlog has
no HTTP surface, so the live check is ` + "`/questlog reload`" + ` plus
"Loaded N quests and M chapters from config." in the server log, a manual step
outside this tool's offline boundary. The offline gates do guarantee: valid
JSON, resolvable references, acyclic progression and schema conformance.
`

// findingsJSON marshals findings as a JSON array: deterministic key order
// (struct field order), subjects already sorted by the gates.
func findingsJSON(findings []gates.Finding) string {
	type row struct {
		Rule     string   `json:"rule"`
		Severity string   `json:"severity"`
		File     string   `json:"file"`
		Line     int      `json:"line"`
		Message  string   `json:"message"`
		Subjects []string `json:"subjects,omitempty"`
	}
	rows := make([]row, 0, len(findings))
	for _, f := range findings {
		rows = append(rows, row{
			Rule:     string(f.Rule),
			Severity: f.Severity.String(),
			File:     f.File,
			Line:     f.Line,
			Message:  f.Message,
			Subjects: f.Subjects,
		})
	}
	data, err := jsonMarshalIndent(rows)
	if err != nil {
		exitf(1, "lint: %v", err)
	}
	return data // jsonMarshalIndent already ends with a newline
}
