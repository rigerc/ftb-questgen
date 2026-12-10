package main

// The pack subcommand tree: `pack manifest build <mods> -o items.json`
// (PLAN.md §8 Item manifests) — the build-once item-id manifest that
// every item check reads instead of rescanning jars.
//
// Exit codes: 0 on a written manifest; 1 on errors; 2 on flag misuse.

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"ftb-questgen/internal/pack"
)

func packCmd(args []string) {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, `usage: ftb-questgen pack manifest build <mods-dir> -o items.json
`)
		exitf(2, "flag misuse (see usage)")
	}
	switch args[0] {
	case "manifest":
		if len(args) < 2 {
			packManifestUsage()
		}
		switch args[1] {
		case "build":
			packManifestBuildCmd(args[2:])

		default:
			packManifestUsage()
		}
	default:
		packManifestUsage()
	}
}

func packManifestUsage() {
	fmt.Fprint(os.Stderr, `usage: ftb-questgen pack manifest build <mods-dir> -o items.json

Builds the pack's item-id manifest once: item ids from lang keys and
recipe results (the FUQ extract_item_ids semantics, dotted-namespace
trap handled). spec check and the other item checks read this manifest
instead of rescanning jars.
`)
	exitf(2, "flag misuse (see usage)")
}

func packManifestBuildCmd(args []string) {
	fs := flag.NewFlagSet("pack manifest build", flag.ExitOnError)
	fs.Usage = packManifestUsage
	out := fs.String("o", "", "manifest file to write (required)")
	flags, positional := splitFlagsAndPositional(args)
	if err := fs.Parse(flags); err != nil {
		exitf(2, "pack manifest build: %v", err)
	}
	if *out == "" || len(positional) != 1 {
		fs.Usage()
		exitf(2, "flag misuse (see usage)")
	}
	man, warnings, err := pack.BuildItemManifest(positional[0], *out)
	if err != nil {
		exitf(1, "pack manifest build: %v", err)
	}
	total := 0
	for _, ns := range man.Namespaces {
		total += ns.Count
	}
	fmt.Printf("wrote %s: %d namespaces, %d item ids from %d jar(s)\n",
		filepath.Base(*out), len(man.Namespaces), total, len(man.SourceJars))
	if len(warnings) > 0 {
		fmt.Printf("warnings (%d):\n", len(warnings))
		for _, w := range warnings {
			fmt.Printf("  %s\n", w)
		}
	}
}
