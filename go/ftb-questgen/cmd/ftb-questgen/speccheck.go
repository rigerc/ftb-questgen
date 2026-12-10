package main

// The spec check subcommand: validate a spec against the schema AND the
// pack's item knowledge (M7, PLAN.md §8 Item manifests).
//
//	ftb-questgen spec check <spec.json> [--items items.json] [--mods DIR]
//
// The structural half is spec.Decode + spec.Validate (unknown keys are
// errors, the graph must resolve). The item half is manifest-backed: the
// manifest (--items, then the FTBQ_ITEMS_MANIFEST /
// QUESTGEN_ITEMS_MANIFEST env) is preferred, the live jar scan (--mods)
// is the fallback, and the check SAYS WHICH SOURCE RAN (§8). Unknown ids
// are WARN, never hard (§1.7: a lang-key manifest is a proxy for the
// registry). TODO:<key> prose tokens are reported as the draft
// placeholders they are.
//
// Exit codes: 0 when the spec is valid (warnings reported, exit stays 0
// — §6.8); 1 on invalid specs or errors; 2 on flag misuse.

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ftb-questgen/internal/pack"
	"ftb-questgen/internal/schema"
	"ftb-questgen/internal/spec"
)

func specCheckCmd(args []string) {
	fs := flag.NewFlagSet("spec check", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `spec check — validate a quest spec against the schema and the pack

Usage:
  ftb-questgen spec check <spec.json> [--target ftb|questlog]
                            [--items items.json] [--mods DIR]

The spec's own target marker wins; --target is the default for a spec
that omits it and a guard that an explicit marker agrees (one target per
spec). Structural errors (unknown keys, wrong-target fields,
unresolvable dependencies or table refs) are fatal. Unknown ITEM ids are
warnings: the item check runs on the item manifest (--items, or
$FTBQ_ITEMS_MANIFEST) when one is given, else on a live jar scan (--mods),
and says which source ran. TODO:<key> prose tokens are draft
placeholders and are reported as such.
`)
		fs.PrintDefaults()
	}
	itemsFlag := fs.String("items", "", "item manifest (pack manifest build) to check against")
	modsFlag := fs.String("mods", "", "mods directory for the live jar-scan fallback")
	targetFlag := fs.String("target", string(schema.TargetFTB), "spec target: ftb|questlog (default ftb; an explicit spec target must agree)")
	flags, positional := splitFlagsAndPositional(args)
	if err := fs.Parse(flags); err != nil {
		exitf(2, "spec check: %v", err)
	}
	if len(positional) != 1 {
		fs.Usage()
		exitf(2, "flag misuse (see usage)")
	}
	specPath := positional[0]

	var target schema.Target
	switch *targetFlag {
	case string(schema.TargetFTB):
		target = schema.TargetFTB
	case string(schema.TargetQuestlog):
		target = schema.TargetQuestlog
	default:
		exitf(2, "spec check: --target %q is not \"ftb\" or \"questlog\"", *targetFlag)
	}
	targetSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "target" {
			targetSet = true
		}
	})

	// --- structural validation --------------------------------------------
	data, err := os.ReadFile(specPath)
	if err != nil {
		exitf(1, "spec check: read spec: %v", err)
	}
	var sp *spec.Spec
	if targetSet {
		sp, err = spec.DecodeAs(data, target)
	} else {
		sp, err = spec.Decode(data)
	}
	if err != nil {
		exitf(1, "spec check: %s: %v", filepath.Base(specPath), err)
	}
	if errs := spec.Validate(sp); len(errs) > 0 {
		lines := make([]string, len(errs))
		for i, e := range errs {
			lines[i] = "  " + e.Error()
		}
		exitf(1, "spec check: %s is not valid:\n%s", filepath.Base(specPath), strings.Join(lines, "\n"))
	}

	// --- prose placeholders / target warnings -------------------------------
	var warns []string
	warns = append(warns, spec.Warnings(sp)...)
	todos := countTODOTokens(sp)
	if todos > 0 {
		warns = append(warns, fmt.Sprintf("%d TODO:<key> prose placeholder(s) — expected in a draft; they become R9 findings if they reach a book", todos))
	}

	// --- item knowledge (manifest first, jar scan fallback) ------------------
	source, err := itemKnowledge(*itemsFlag, *modsFlag)
	if err != nil {
		// An explicitly named manifest that cannot be read is fatal (the
		// caller asked for that file); an unusable --mods dir only skips
		// the item check with a warning.
		if *itemsFlag != "" {
			exitf(1, "spec check: %v", err)
		}
		warns = append(warns, "item check skipped: "+err.Error())
	} else if source != nil {
		unknown := pack.UnknownItems(source.IDs, spec.ItemRefs(sp))
		if len(unknown) > 0 {
			warns = append(warns, fmt.Sprintf(
				"%d item id(s) not in %s (WARN, never hard — a lang-key manifest is a proxy for the registry):",
				len(unknown), source.Source))
			for _, id := range unknown {
				warns = append(warns, "  "+id)
			}
		} else {
			fmt.Printf("items: all %d id(s) known to %s\n", len(spec.ItemRefs(sp)), source.Source)
		}
	}

	if len(warns) > 0 {
		fmt.Printf("spec is valid; %d warning(s):\n", len(warns))
		for _, w := range warns {
			fmt.Println("  " + w)
		}
	} else {
		fmt.Printf("spec is valid: %d chapter(s), %d quest(s)\n", len(sp.Chapters), questCount(sp))
	}
}

// itemKnowledge resolves the known-item set: --items, then the env
// manifests, then the --mods jar scan. nil (with a nil error) means no
// source was available — the caller notes the skip.
func itemKnowledge(itemsFlag, modsFlag string) (*pack.ItemSource, error) {
	if path := itemsFlag; path != "" {
		src, err := pack.KnownItemIDs("", path)
		if err != nil {
			return nil, err
		}
		return &src, nil
	}
	for _, env := range []string{"FTBQ_ITEMS_MANIFEST", "QUESTGEN_ITEMS_MANIFEST"} {
		if path := os.Getenv(env); path != "" {
			src, err := pack.KnownItemIDs("", path)
			if err != nil {
				return nil, fmt.Errorf("%s=%s: %w", env, path, err)
			}
			return &src, nil
		}
	}
	if modsFlag != "" {
		src, err := pack.KnownItemIDs(modsFlag, "")
		if err != nil {
			return nil, err
		}
		return &src, nil
	}
	return nil, nil
}

// countTODOTokens counts TODO:<key> placeholder lines in quest
// descriptions (the draft's prose tokens).
func countTODOTokens(sp *spec.Spec) int {
	n := 0
	for _, c := range sp.Chapters {
		for _, q := range c.Quests {
			for _, line := range q.Description {
				if strings.HasPrefix(line, "TODO:") {
					n++
				}
			}
		}
	}
	return n
}

func questCount(sp *spec.Spec) int {
	n := 0
	for _, c := range sp.Chapters {
		n += len(c.Quests)
	}
	return n
}
