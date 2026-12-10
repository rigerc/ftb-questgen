package main

// The generate subcommand: pack scan → draft spec (M7, PLAN.md §8).
//
//	ftb-questgen generate --pack <mods> --mod <modid> [--out spec/]
//	                   [--density N] [--max-depth D] [--module 0x70]
//	                   [--reward lean|standard|generous] [--reward-mult N]
//
// Generation is a pack-scan → spec compiler; the spec is always its
// output, never a book (§6.12). The spec is validated before it is
// written (it validates by construction — the defensive check makes a
// generator bug impossible to ship silently) and written atomically.
//
// Exit codes: 0 on a written spec; 1 on errors (including a dependency
// cycle or a generated spec that fails validation); 2 on flag misuse.

import (
	"flag"
	"fmt"
	"os"

	"ftb-questgen/internal/rewardpolicy"
	"path/filepath"
	"strings"

	"ftb-questgen/internal/fsutil"
	"ftb-questgen/internal/gen"
	"ftb-questgen/internal/modindex"
	"ftb-questgen/internal/pack"
	"ftb-questgen/internal/qid"
	"ftb-questgen/internal/spec"
)

func generateCmd(args []string) {
	fs := flag.NewFlagSet("generate", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `generate — draft a quest spec from a mod's recipe graph

Usage:
  ftb-questgen generate --pack <mods-dir> --mod <modid> [--out spec/]
                        [--density N] [--max-depth D] [--module 0x70]
                        [--reward lean|standard|generous] [--reward-mult N]

The output is a DRAFT spec (JSON): progression is derived from the pack's
recipes, titles/subtitles are templated from item display names, and
description lines are TODO:<key> placeholders — the prose is yours.
Review the spec, then build.
`)
		fs.PrintDefaults()
	}
	packFlag := fs.String("pack", "", "mods directory of the pack (required)")
	modFlag := fs.String("mod", "", "the target mod id (required)")
	outFlag := fs.String("out", "spec", "output directory for the spec file")
	density := fs.Int("density", 0, "cap quests in the chapter (0 = uncapped)")
	maxDepth := fs.Int("max-depth", 0, "cap prerequisite chain depth (0 = uncapped)")
	moduleFlag := fs.String("module", "0x70", "qid module number (0x70–0x7F are reserved for generated content)")
	reward := fs.String("reward", "standard", "reward scale: lean, standard or generous")
	rewardMult := fs.Float64("reward-mult", 0, "reward scale multiplier (overrides --reward)")

	if err := fs.Parse(args); err != nil {
		exitf(2, "generate: %v", err)
	}
	if *packFlag == "" || *modFlag == "" {
		fs.Usage()
		exitf(2, "flag misuse (see usage)")
	}

	module, err := qid.ParseModule(*moduleFlag)
	if err != nil {
		exitf(2, "generate: --module: %v", err)
	}
	mult, err := rewardMultiplier(*reward, *rewardMult)
	if err != nil {
		exitf(2, "generate: %v", err)
	}

	// --- pack scan --------------------------------------------------------
	rec, err := pack.Scan(*packFlag, pack.WithIndexReader(modindex.PackReader()))
	if err != nil {
		exitf(1, "generate: %v", err)
	}
	content, err := pack.ScanContent(resolveContentDir(*packFlag, rec))
	if err != nil {
		exitf(1, "generate: %v", err)
	}

	// --- generate -----------------------------------------------------------
	res, err := gen.Generate(content, gen.Options{
		Mod:      *modFlag,
		Module:   module,
		Density:  *density,
		MaxDepth: *maxDepth,
		Rewards:  gen.DefaultRewardPolicy(),
	})
	if err != nil {
		exitf(1, "generate: %v", err)
	}
	if mult != 1 {
		if _, err := gen.Scale(res.Spec, mult); err != nil {
			exitf(1, "generate: --reward: %v", err)
		}
	}

	// Defensive validation: the spec validates by construction; failing
	// here is a generator bug, and writing it anyway would be a silent
	// success.
	if errs := spec.Validate(res.Spec); len(errs) > 0 {
		lines := make([]string, len(errs))
		for i, e := range errs {
			lines[i] = "  " + e.Error()
		}
		exitf(1, "generate: the generated spec does not validate (this is a generator bug):\n%s", strings.Join(lines, "\n"))
	}

	// --- write ------------------------------------------------------------
	data, err := spec.Encode(res.Spec)
	if err != nil {
		exitf(1, "generate: %v", err)
	}
	outDir := *outFlag
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		exitf(1, "generate: create %s: %v", outDir, err)
	}
	outPath := filepath.Join(outDir, *modFlag+".json")
	if err := fsutil.WriteFileAtomic(outPath, data, 0o644); err != nil {
		exitf(1, "generate: %v", err)
	}

	fmt.Printf("wrote %s: %d quest(s) (%d mod, %d prerequisite) from %d recipe(s)\n",
		outPath, res.Stats.Quests, res.Stats.ModQuests, res.Stats.Prereqs, res.Stats.Recipes)
	fmt.Printf("this is a draft: review it, author the TODO prose, then build.\n")
	if len(res.Warnings) > 0 {
		fmt.Printf("warnings (%d):\n", len(res.Warnings))
		for _, w := range res.Warnings {
			fmt.Printf("  %s\n", w)
		}
	}
}

// rewardMultiplier resolves --reward / --reward-mult: the named scales
// come from internal/rewardpolicy (4vq.6's generate/balance symmetry —
// lean 0.5, standard 1, generous 2, §8), so generate and balance can
// never disagree about what a scale means; an explicit --reward-mult
// overrides the named scale; 0 means "use --reward".
func rewardMultiplier(name string, mult float64) (float64, error) {
	if mult != 0 {
		if mult < 0 {
			return 0, fmt.Errorf("--reward-mult %g must be positive", mult)
		}
		return mult, nil
	}
	switch name {
	case "lean":
		return rewardpolicy.ScaleLeanMult, nil
	case "standard", "":
		return rewardpolicy.ScaleStandardMult, nil
	case "generous":
		return rewardpolicy.ScaleGenerousMult, nil
	default:
		return 0, fmt.Errorf("unknown --reward %q (want lean, standard or generous)", name)
	}
}
