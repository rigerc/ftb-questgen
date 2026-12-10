package main

// The balance subcommand: the §9 reward-balance report (M8, rewards epic
// 4vq.6).
//
//	ftb-questgen balance <book-dir> [--policy policy.json] [--strict] [--json]
//
// REPORT ONLY: exit 0 whenever a report was produced, flags or not —
// taste does not block a merge, and a book with odd numbers still loads.
// --strict turns flags into exit 1 for CI use; balance is never part of
// the merge gate.

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"ftb-questgen/internal/balance"
	"ftb-questgen/internal/book"
	"ftb-questgen/internal/rewardpolicy"
)

func balanceCmd(args []string) {
	fs := flag.NewFlagSet("balance", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `balance — offline reward-balance report (report-only)

Usage:
  ftb-questgen balance <book-dir> [--policy policy.json] [--strict] [--json]

Metrics per §9: per-quest reward counts, XP (xp vs xp_levels, per chapter /
per dependency depth / book median) against the generator's own curve
(internal/rewardpolicy: base + perChapter × chapterIndex, × scale), item
count distribution and stack-scale rewards, reward-table weights and
P(nothing), and the xp/item/table/command mix. Flags are review hints, not
errors; exit is 0 whenever a report was produced.
`)
		fs.PrintDefaults()
	}
	policyFile := fs.String("policy", "", "reward policy JSON (defaults match the generator's curve; see PLAN.md §9)")
	strict := fs.Bool("strict", false, "exit 1 when any flag fired (CI use; never part of the merge gate)")
	asJSON := fs.Bool("json", false, "machine-readable output")

	flags, positional := flagsFirst(args, map[string]bool{"policy": true})
	if err := fs.Parse(flags); err != nil {
		exitf(2, "balance: %v", err)
	}
	if len(positional) != 1 {
		fs.Usage()
		exitf(2, "flag misuse")
	}

	policy := rewardpolicy.Default()
	if *policyFile != "" {
		data, err := os.ReadFile(*policyFile)
		if err != nil {
			exitf(1, "balance: read policy: %v", err)
		}
		p, err := rewardpolicy.DecodePolicy(data)
		if err != nil {
			exitf(1, "balance: %s: %v", filepath.Base(*policyFile), err)
		}
		policy = p
	}
	// The flag wins over the policy file: it is the run's explicit intent.
	if *strict {
		policy.Strict = true
	}
	ftbOnlyDir("balance", positional[0])

	b, err := book.Load(positional[0])
	if err != nil {
		exitf(1, "balance: %v", err)
	}
	rep := balance.Analyze(b, policy)

	if *asJSON {
		out, err := jsonMarshalIndent(rep)
		if err != nil {
			exitf(1, "balance: %v", err)
		}
		fmt.Print(out)
	} else {
		for _, line := range rep.Render() {
			fmt.Println(line)
		}
	}

	if policy.Strict && len(rep.Flags) > 0 {
		exitCodeFn(1)
	}
}
