package main

// The scan subcommand: pack detection + jar content indexing (M7).
//
//	ftb-questgen scan [--mods <dir>] [--json-ready]
//
// It prints the run record — the pack detection (source, manifest, mod
// list) plus the M7 content scan (jars, items, recipes, tags, nested
// jars, warnings). --json-ready emits the same summary as JSON with
// stable keys; the full --json output of every command is M8 (PLAN.md
// §7).
//
// Exit codes: 0 on a scan (warnings reported, exit stays 0 — §6.8);
// 1 on errors; 2 on flag misuse.

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ftb-questgen/internal/modindex"
	"ftb-questgen/internal/pack"
)

func scanCmd(args []string) {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `scan — index a pack's mods: detection, jars, items, recipes, tags

Usage:
  ftb-questgen scan [--mods <dir>] [--json-ready]

The mods directory may be an instance/pack root (the manifest is detected
upward and the mods dir chosen per source) or the mods dir itself.
`)
		fs.PrintDefaults()
	}
	modsFlag := fs.String("mods", "", "mods directory (or pack root) to scan")
	jsonReady := fs.Bool("json-ready", false, "print the summary as JSON")
	flags, positional := splitFlagsAndPositional(args)
	if err := fs.Parse(flags); err != nil {
		exitf(2, "scan: %v", err)
	}
	modsDir := *modsFlag
	if modsDir == "" && len(positional) > 0 {
		modsDir = positional[0] // the M0 usage's positional form
	}
	if modsDir == "" {
		fs.Usage()
		exitf(2, "flag misuse (see usage)")
	}

	// Pack detection and per-mod metadata, exactly as production scan
	// would see it (Prism .index reader registered).
	rec, err := pack.Scan(modsDir, pack.WithIndexReader(modindex.PackReader()))
	if err != nil {
		exitf(1, "scan: %v", err)
	}
	content, contentErr := pack.ScanContent(resolveContentDir(modsDir, rec))

	summary := buildScanSummary(rec, content, contentErr, modsDir)
	if *jsonReady {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(summary); err != nil {
			exitf(1, "scan: %v", err)
		}
		return
	}
	printScanSummary(summary)
}

// resolveContentDir picks the directory whose jars the content scan
// reads: the directory given when it holds jars itself, else a mods dir
// under a detected pack root, else the directory given (its warnings
// will say what it found).
func resolveContentDir(given string, rec *pack.RunRecord) string {
	if dirHasJars(given) {
		return given
	}
	if rec != nil {
		for _, cand := range []string{
			filepath.Join(rec.Root, "mods"),
			filepath.Join(rec.Root, "minecraft", "mods"),
			filepath.Join(rec.Root, ".minecraft", "mods"),
			filepath.Join(rec.Root, "overrides", "mods"),
		} {
			if dirHasJars(cand) {
				return cand
			}
		}
	}
	return given
}

func dirHasJars(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Type().IsRegular() && strings.EqualFold(filepath.Ext(e.Name()), ".jar") {
			return true
		}
	}
	return false
}

// scanSummary is the run record the command prints. Field order is
// fixed; JSON output uses the same keys.
type scanSummary struct {
	Pack     string   `json:"pack"`
	Source   string   `json:"source"`
	Root     string   `json:"root"`
	Mods     int      `json:"mods"`
	Jars     int      `json:"jars"`
	Nested   int      `json:"nested_jars"`
	Items    int      `json:"items"`
	Recipes  int      `json:"recipes"`
	Tags     int      `json:"tags"`
	Warnings []string `json:"warnings"`
	Error    string   `json:"error,omitempty"`
}

func buildScanSummary(rec *pack.RunRecord, content *pack.Content, contentErr error, modsDir string) scanSummary {
	name := ""
	if rec.Manifest != nil {
		name = rec.Manifest.Name
	}
	s := scanSummary{
		Pack:   name,
		Source: string(rec.Source),
		Root:   rec.Root,
		Mods:   len(rec.Mods),
	}
	for _, w := range rec.Warnings {
		s.Warnings = append(s.Warnings, w)
	}
	if contentErr != nil {
		s.Error = contentErr.Error()
		return s
	}
	if content != nil {
		for _, j := range content.Jars {
			if j.NestedIn == "" {
				s.Jars++
			} else {
				s.Nested++
			}
		}
		s.Items = len(content.Items)
		s.Recipes = len(content.Recipes)
		s.Tags = len(content.Tags)
		s.Warnings = append(s.Warnings, content.Warnings...)
	}
	if s.Warnings == nil {
		s.Warnings = []string{}
	}
	return s
}

func printScanSummary(s scanSummary) {
	fmt.Printf("pack: %s (source %s)\n", s.Root, s.Source)
	if s.Pack != "" {
		fmt.Printf("name: %s\n", s.Pack)
	}
	fmt.Printf("mods: %d\n", s.Mods)
	fmt.Printf("jars: %d scanned, %d nested\n", s.Jars, s.Nested)
	fmt.Printf("items: %d\n", s.Items)
	fmt.Printf("recipes: %d\n", s.Recipes)
	fmt.Printf("tags: %d\n", s.Tags)
	if s.Error != "" {
		fmt.Printf("content scan: %s\n", s.Error)
	}
	if len(s.Warnings) > 0 {
		fmt.Printf("warnings (%d):\n", len(s.Warnings))
		for _, w := range s.Warnings {
			fmt.Printf("  %s\n", w)
		}
	}
}
