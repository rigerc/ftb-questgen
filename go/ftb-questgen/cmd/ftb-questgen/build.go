package main

// The build subcommand: spec → donor book (M4 of PLAN.md §7).
//
//	ftb-questgen build --spec <spec.json> --out <book_dir>
//	                   [--format auto|1.21|1.20] [--module 0x70]
//
// stdlib flag per subcommand (no CLI framework), matching the dispatch
// style of the M0 skeleton. Exit codes: 0 on a built book (warnings
// reported, exit stays 0 — §6.8: non-zero only on hard findings or errors);
// 1 on errors or hard findings; 2 on flag misuse.

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ftb-questgen/internal/emit"
	"ftb-questgen/internal/qid"
	"ftb-questgen/internal/schema"
	"ftb-questgen/internal/spec"
	"ftb-questgen/internal/style"
)

func buildCmd(args []string) {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `build — emit a donor book (FTB) or a Questlog staging tree from a quest spec

Usage:
  ftb-questgen build --spec <spec.json> --out <dir>
                     [--target ftb|questlog] [--format auto|1.21|1.20] [--module 0x70]

The spec's own target marker wins; --target is the default for a spec that
omits it and a guard that an explicit marker agrees (one target per spec).
FTB target: the spec is validated first (unknown keys are errors); the
built book is linted (R1–R13) and geometry-checked (L1–L10) before the
command exits — a hard finding fails the build. Draft TODO:<key> prose
tokens are expected in drafts and reported as R9 warnings.
Questlog target: the output is a staging tree (chapters/**.json +
quests/**.json) the game loads from config/questlog/; --format and
--module are FTB concepts and are refused. Copy the tree into an
instance's config/questlog/ yourself — this tool never touches a live
instance — and validate it with lint --target questlog.
`)
		fs.PrintDefaults()
	}
	specPath := fs.String("spec", "", "quest spec (JSON, required)")
	outDir := fs.String("out", "", "output directory to write (required; must be new or empty)")
	targetFlag := fs.String("target", string(schema.TargetFTB), "spec target: ftb (donor book) or questlog (staging tree; an explicit spec target must agree)")
	format := fs.String("format", "auto", "book text style: auto, 1.21 (lang-style), 1.20 (inline-style)")
	moduleFlag := fs.String("module", "0x70", "qid module number (0x70–0x7F are reserved for generated content)")
	if err := fs.Parse(args); err != nil {
		exitf(2, "build: %v", err)
	}
	if *specPath == "" || *outDir == "" {
		fs.Usage()
		exitf(2, "flag misuse (see usage)")
	}

	// --- target ------------------------------------------------------------
	var target schema.Target
	switch *targetFlag {
	case string(schema.TargetFTB):
		target = schema.TargetFTB
	case string(schema.TargetQuestlog):
		target = schema.TargetQuestlog
	default:
		exitf(2, "build: --target %q is not \"ftb\" or \"questlog\"", *targetFlag)
	}
	targetSet := false
	formatSet := false
	moduleSet := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "target":
			targetSet = true
		case "format":
			formatSet = true
		case "module":
			moduleSet = true
		}
	})

	// --- module (FTB target only) -----------------------------------------
	module := spec.DefaultModule
	moduleExplicit := moduleSet
	if moduleExplicit {
		m, err := qid.ParseModule(*moduleFlag)
		if err != nil {
			exitf(2, "build: --module: %v", err)
		}
		module = m
	}

	// --- spec -----------------------------------------------------------
	data, err := os.ReadFile(*specPath)
	if err != nil {
		exitf(1, "build: read spec: %v", err)
	}
	// Same decode semantics as spec check --target (QL2): an explicit spec
	// marker must agree with the requested target, an omitted marker takes
	// the flag; with no flag, the marker dispatches on its own.
	var sp *spec.Spec
	if targetSet {
		sp, err = spec.DecodeAs(data, target)
	} else {
		sp, err = spec.Decode(data)
	}
	if err != nil {
		exitf(1, "build: %s: %v", filepath.Base(*specPath), err)
	}
	if errs := spec.Validate(sp); len(errs) > 0 {
		lines := make([]string, len(errs))
		for i, e := range errs {
			lines[i] = "  " + e.Error()
		}
		exitf(1, "build: spec is not valid:\n%s", strings.Join(lines, "\n"))
	}

	// --- dispatch ---------------------------------------------------------
	if sp.Target == schema.TargetQuestlog {
		// --format and --module are FTB emission concepts with no Questlog
		// meaning (QUESTLOG-PLAN §4); refusing them beats silently ignoring.
		if formatSet || moduleSet {
			exitf(2, "build: --format/--module are FTB-only; a questlog build has neither (QUESTLOG-PLAN.md §4)")
		}
		res, err := emit.BuildQuestlog(sp, emit.QuestlogOptions{Dir: *outDir})
		if err != nil {
			exitf(1, "build: %v", err)
		}
		fmt.Printf("built %s: %d chapter(s), %d quest(s), %d file(s) (questlog staging tree; validate with: ftb-questgen lint --target questlog %s)\n",
			res.Dir, res.Chapters, res.Quests, len(res.Files), res.Dir)
		if len(res.Findings) > 0 {
			fmt.Printf("%d warning(s):\n", len(res.Findings))
			for _, f := range res.Findings {
				fmt.Printf("  %s\n", f)
			}
		}
		return
	}

	// The spec may name the module; the flag wins when it was given.
	if !moduleExplicit && sp.ModuleSet {
		module = sp.Module
	}

	// --- style ------------------------------------------------------------
	kind, err := resolveFormat(*format, *outDir)
	if err != nil {
		exitf(2, "build: --format: %v", err)
	}

	// --- build ------------------------------------------------------------
	res, err := emit.Build(sp, emit.Options{Module: module, Style: kind, Dir: *outDir})
	if err != nil {
		exitf(1, "build: %v", err)
	}

	fmt.Printf("built %s: %d chapter(s), %d quest(s), %d reward table(s), %d file(s)\n",
		res.Dir, res.Chapters, res.Quests, res.Tables, len(res.Files))
	if len(res.Findings) > 0 {
		fmt.Printf("%d warning(s):\n", len(res.Findings))
		for _, f := range res.Findings {
			fmt.Printf("  %s\n", f)
		}
	}
}

// resolveFormat maps --format to a style kind. auto follows the out target:
// an existing book directory is detected from its files (the structural
// rule, §1.1); anything else builds lang-style (1.21), the format new
// donor books ship in.
func resolveFormat(format, outDir string) (style.Kind, error) {
	switch format {
	case "1.21", "lang":
		return style.StyleLang, nil
	case "1.20", "inline":
		return style.StyleInline, nil
	case "auto", "":
		if fi, err := os.Stat(outDir); err == nil && fi.IsDir() && looksLikeBook(outDir) {
			return style.Detect(outDir)
		}
		return style.StyleLang, nil
	default:
		return style.StyleInline, fmt.Errorf("unknown format %q (want auto, 1.21 or 1.20)", format)
	}
}

func looksLikeBook(dir string) bool {
	for _, name := range []string{"chapters", "lang", "reward_tables", "chapter_groups.snbt", "data.snbt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

// exitfFn is indirect so CLI tests can observe the exit code instead of
// ending the test binary (merge's tests swap the whole exit path); exitHook
// lets tests intercept the exit inside realExitf (M7's tests). Production
// behavior is identical either way: the message goes to stderr, then the
// process exits.
var exitfFn = realExitf

// exitHook is the indirection M7's CLI tests use to intercept process exits
// (CI forbids subprocesses). Production leaves it nil.
var exitHook func(code int)

func exitf(code int, format string, args ...any) {
	exitfFn(code, format, args...)
}

func realExitf(code int, format string, args ...any) {
	fmt.Fprintf(os.Stderr, "ftb-questgen "+format+"\n", args...)
	if exitHook != nil {
		exitHook(code)
	}
	os.Exit(code)
}
