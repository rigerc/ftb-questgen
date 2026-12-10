package main

// The lint subcommand: the gates' CLI wiring, which M6 left for M8.
//
//	ftb-questgen lint <book-dir> [--kubejs DIR] [--strict] [--json]
//
// Exit codes: 0 when no blocking findings (§6.8: a clean lint is never
// proof of a loadable book — see M9's verify); 1 on blocking findings or
// errors; 2 on flag misuse. --strict promotes the warn rules to blocking
// (internal/gates.BlockingFindings).

import (
	"flag"
	"fmt"

	"ftb-questgen/internal/gates"
)

func lintCmd(args []string) {
	fs := flag.NewFlagSet("lint", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `lint — offline SNBT rules over a book (R1–R20)

Usage:
  ftb-questgen lint <book-dir> [--kubejs DIR] [--strict] [--json]

Findings print in the Python oracle's textual form; --json emits them as a
machine-readable array. Exit 1 when any finding blocks the run (hard
findings always; warns too under --strict).
`)
		fs.PrintDefaults()
	}
	kubejs := fs.String("kubejs", "", "the pack's kubejs directory (R16: custom rewards ↔ customReward handlers)")
	strict := fs.Bool("strict", false, "promote warn findings to blocking")
	asJSON := fs.Bool("json", false, "machine-readable output")

	flags, positional := flagsFirst(args, map[string]bool{"kubejs": true})
	if err := fs.Parse(flags); err != nil {
		exitf(2, "lint: %v", err)
	}
	if len(positional) != 1 {
		fs.Usage()
		exitf(2, "flag misuse")
	}

	findings, err := gates.LintDirWith(positional[0], gates.LintOptions{KubeJS: *kubejs})
	if err != nil {
		exitf(1, "lint: %v", err)
	}

	if *asJSON {
		fmt.Print(findingsJSON(findings))
	} else {
		for _, f := range findings {
			fmt.Println(f.String())
		}
	}
	blocked := gates.BlockingFindings(findings, *strict)
	if !*asJSON {
		fmt.Printf("%d finding(s), %d blocking\n", len(findings), len(blocked))
	}
	if len(blocked) > 0 {
		exitCodeFn(1)
	}
}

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
