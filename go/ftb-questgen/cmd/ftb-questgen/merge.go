package main

// The merge subcommand: donor chapters → a copy of an existing book
// (M5 of PLAN.md §7, rewards epic ftb-ques-4vq.4). The library does the
// work; this file is flags, exit codes and the printed report.
//
//	ftb-questgen merge <book-dir> <donor-dir> --out <dir>
//	                   [--only NAME...] [--chapter NAME] [--title REGEX]
//	                   [--seed TEXT] [--force] [--dry-run]
//
// Exit codes: 0 merged (warnings reported, exit stays 0 — §6.8); 1 on
// errors, refusals or hard findings; 2 on flag misuse; 3 while the target
// instance's client is running (the bridge port answers or runtime.json is
// fresh — PLAN §4; --force overrides).

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ftb-questgen/internal/merge"
)

func mergeCmd(args []string) {
	fs := flag.NewFlagSet("merge", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `merge — add donor chapters to a copy of an existing book

Usage:
  ftb-questgen merge <book-dir> <donor-dir> --out <dir> [flags]

The target book directory is never written in place: the merged result goes
to --out (a copy of the target, or an existing book directory to merge into
again). data.snbt is never written. Referenced donor reward tables copy in
id-preserving: same id + same content reuses the target's file, same id +
different content is refused. A qid-scheme donor (module 0x70–0x7F) keeps
its ids; a foreign donor is restamped with --seed. Backups are written next
to --out, UTC-timestamped.
`)
		fs.PrintDefaults()
	}
	outDir := fs.String("out", "", "merged book directory (required; must not be the target itself)")
	only := fs.String("only", "", "prepared donor: comma-separated chapter stems/names to merge (default: all)")
	chapter := fs.String("chapter", "", "raw donor: select by chapter file stem, filename field, or exact title")
	title := fs.String("title", "", "raw donor: select by case-insensitive title regex (most quests wins)")
	seed := fs.String("seed", "", "foreign donor: restamp seed (deterministic; required for non-qid donors)")
	force := fs.Bool("force", false, "proceed even when the target instance's client looks live")
	dryRun := fs.Bool("dry-run", false, "print the plan, write nothing")
	if err := fs.Parse(args); err != nil {
		exitf(2, "merge: %v", err)
	}
	if fs.NArg() != 2 || *outDir == "" {
		fs.Usage()
		os.Exit(2)
	}
	bookDir, donorDir := fs.Arg(0), fs.Arg(1)

	var onlyList []string
	if *only != "" {
		onlyList = strings.Split(*only, ",")
	}

	res, err := merge.Run(merge.Options{
		Book:    bookDir,
		Donor:   donorDir,
		Out:     *outDir,
		Only:    onlyList,
		Chapter: *chapter,
		Title:   *title,
		Seed:    *seed,
		Force:   *force,
		DryRun:  *dryRun,
	})
	reportMerge(res)
	if err != nil {
		code := 1
		if strings.Contains(err.Error(), "client looks live") || strings.Contains(err.Error(), "client is running") {
			code = 3
		}
		exitf(code, "merge: %v", err)
	}
	if !*dryRun {
		fmt.Printf("  backup: %s\n", res.Backup)
	}
}

// reportMerge prints the result the way the oracle does: the plan line, the
// merged chapters, the table decisions and the warning lines.
func reportMerge(res merge.Result) {
	if len(res.Chapters) > 0 {
		fmt.Printf("merged %d chapter(s) into %s\n", len(res.Chapters), res.Out)
		for _, c := range res.Chapters {
			fmt.Printf("  + %s\n", filepath.ToSlash(c))
		}
	}
	for _, gid := range res.GroupsAdded {
		fmt.Printf("  group added: %s\n", gid)
	}
	for _, r := range res.GroupsReused {
		fmt.Printf("  group reused: %s -> %s\n", r[0], r[1])
	}
	for _, t := range res.TablesCopied {
		fmt.Printf("  table copied: %s\n", filepath.ToSlash(t))
	}
	for _, t := range res.TablesReused {
		fmt.Printf("  table reused: %s\n", t)
	}
	for _, t := range res.TablesDropped {
		fmt.Printf("  table dropped (unreferenced): %s\n", t)
	}
	fmt.Printf("  lang keys added: %d (existing keys kept; %d dropped)\n", res.LangKeysAdded, res.LangKeysDropped)
	for _, w := range res.Warnings {
		fmt.Println(w)
	}
}
