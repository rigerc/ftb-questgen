package main

// The layout subcommand: the geometry gate's CLI wiring (M3 of PLAN.md §7,
// internal/layout L1–L10), which M3 left for the command surface.
//
//	ftb-questgen layout <book-dir> [--json]
//
// Same shape as lint: findings print in the Python oracle's textual form
// (layout_check.py's output), --json emits them as an array. Exit codes:
// 0 when no hard finding, 1 on hard findings or errors, 2 on flag misuse.
// WARN-level rules (L4 orphan, L5 long edge, L8 image adrift, L9/L10 line
// geometry) never block; --strict is lint's knob and layout has none —
// the geometry gate's contract is the emitter's (§6.6): placed output
// must carry zero HARD findings.

import (
	"flag"
	"fmt"

	"ftb-questgen/internal/gates"
	"ftb-questgen/internal/layout"
)

func layoutCmd(args []string) {
	fs := flag.NewFlagSet("layout", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `layout — offline geometry gate over a book (L1–L10)

Usage:
  ftb-questgen layout <book-dir> [--json]

Overlap (L1), stacked decoratives (L2), bounds (L3), orphaned nodes (L4,
warn), long dependency edges (L5, warn), adrift images (L8, warn) and the
line-under-node rules (L9/L10, warn). Exit 1 when a hard finding blocks.
`)
		fs.PrintDefaults()
	}
	asJSON := fs.Bool("json", false, "machine-readable output")

	flags, positional := flagsFirst(args, nil)
	if err := fs.Parse(flags); err != nil {
		exitf(2, "layout: %v", err)
	}
	if len(positional) != 1 {
		fs.Usage()
		exitf(2, "flag misuse")
	}
	ftbOnlyDir("layout", positional[0])

	findings, err := layout.CheckDir(positional[0])
	if err != nil {
		exitf(1, "layout: %v", err)
	}

	if *asJSON {
		fmt.Print(findingsJSON(findings))
	} else {
		for _, f := range findings {
			fmt.Println(f.String())
		}
	}
	blocked := gates.HardFindings(findings)
	if !*asJSON {
		fmt.Printf("%d finding(s), %d hard\n", len(findings), len(blocked))
	}
	if len(blocked) > 0 {
		exitCodeFn(1)
	}
}
