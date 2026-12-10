// Command ftb-questgen builds, merges, lint-checks and verifies FTB Quests
// books for Minecraft 1.21 without a Python toolchain.
//
// M0 is a skeleton: the command surface exists so the flags and help text are
// reviewable, but every subcommand except `version` and `doctor` exits 2 with
// "not implemented". See PLAN.md for the milestones that fill them in.
package main

import (
	"fmt"
	"os"
	"runtime"
)

// version is overridden at build time:
//
//	go build -ldflags "-X main.version=$(git describe --tags --always)"
var version = "dev"

const usage = `ftb-questgen — FTB Quests books for Minecraft 1.21

Usage:
  ftb-questgen <command> [flags]

Commands:
  version                     print the build version
  doctor                      report environment and spec/toolchain probes
  spec check <spec.json>      validate a quest spec against the schema and
                              the pack's items [--items items.json] [--mods DIR]
  generate   --pack <mods>    draft a quest spec from a mod's recipe graph
             --mod <modid>    [--out spec/] [--density N] [--max-depth D]
                              [--module 0x70] [--reward lean|standard|generous]
  build      --spec <file>    emit a donor book (chapters/, lang/, groups)
             --out <dir>      [--target ftb|questlog] [--format auto|1.21|1.20]
                              [--module 0x70]; questlog emits a staging tree
  scan       [--mods <dir>]   index items, recipes and tags from mod jars
  pack manifest build <mods>  build the pack's item-id manifest (-o items.json)
  lint       <book-dir>       offline rules (R1-R20) [--target ftb|questlog]
                              [--strict] [--json]; questlog: [--items]
                              [--questlog-loose] [--allow-at-e], exit 3 on a
                              quest_complete cycle
  layout     <book-dir>       offline geometry gate, FTB only (overlap/orphan/bounds) [--json]
  merge      <book> <donor>   FTB only: merge donor chapters into a copy of <book>
              --out <dir>      [--chapter NAME] [--title REGEX] [--seed TEXT]
  balance    <book-dir>       FTB only: reward-balance report (report-only; --policy, --strict, --json)
  verify     <book-dir>       FTB only: disk vs loaded book, joined on filename [--payload, --json]

Run "ftb-questgen <command> -h" for the flags of one command.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		exitf(2, "flag misuse (see usage)")
	}
	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "version", "-version", "--version":
		fmt.Printf("ftb-questgen %s (%s/%s, %s)\n", version, runtime.GOOS, runtime.GOARCH, runtime.Version())
	case "help", "-h", "--help":
		fmt.Print(usage)
	case "doctor":
		doctor()
	case "build":
		buildCmd(args)
	case "merge":
		mergeCmd(args)
	case "pack":
		packCmd(args)
	case "generate":
		generateCmd(args)
	case "scan":
		scanCmd(args)
	case "spec":
		// "spec check <spec>" — the subcommand word is not a flag or a
		// positional of specCheckCmd.
		if len(args) > 0 && args[0] == "check" {
			args = args[1:]
		}
		specCheckCmd(args)
	// M8 subcommands: lint gates wiring, balance, verify.
	case "lint":
		lintCmd(args)
	case "layout":
		layoutCmd(args)
	case "balance":
		balanceCmd(args)
	case "verify":
		verifyCmd(args)
	default:
		fmt.Fprintf(os.Stderr, "ftb-questgen: unknown command %q\n\n%s", cmd, usage)
		exitf(2, "flag misuse (see usage)")
	}
}

// doctor reports what the tool can see. It is the only subcommand that is
// real in M0, because "why does this machine differ" is the first question
// when a book misbehaves.
func doctor() {
	fmt.Println("ftb-questgen doctor")
	fmt.Printf("  version: %s\n", version)
	fmt.Printf("  runtime: %s/%s %s\n", runtime.GOOS, runtime.GOARCH, runtime.Version())
	for _, probe := range []struct{ name, path string }{
		{"mods dir (FTBQ_MODS)", env("FTBQ_MODS", "QUESTGEN_MODS")},
		{"spec (FTBQ_SPEC)", env("FTBQ_SPEC", "QUESTGEN_SPEC")},
	} {
		if probe.path == "" {
			fmt.Printf("  %-28s (unset)\n", probe.name)
			continue
		}
		if _, err := os.Stat(probe.path); err != nil {
			fmt.Printf("  %-28s %s (missing)\n", probe.name, probe.path)
			continue
		}
		fmt.Printf("  %-28s %s\n", probe.name, probe.path)
	}
	fmt.Println("  status: all subcommands implemented (M0-M9); verify needs the quest bridge or --payload")
}

// env reads the first non-empty variable; FTBQ_* is the documented name and
// QUESTGEN_* keeps the Python tool's environment working during cutover.
func env(names ...string) string {
	for _, name := range names {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return ""
}

func notImplemented(name string) {
	fmt.Fprintf(os.Stderr, "ftb-questgen %s: not implemented yet (see PLAN.md)\n", name)
	exitf(2, "flag misuse (see usage)")
}
