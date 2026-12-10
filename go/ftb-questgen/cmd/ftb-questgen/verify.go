package main

// The verify subcommand: disk-vs-live reconciliation over the quest
// bridge's HTTP API (M8, PLAN §6.10).
//
//	ftb-questgen verify <book-dir> [--payload FILE] [--health FILE] [--json]
//
// Without --payload it discovers the bridge config (runtime.json) above
// the book and performs the two GETs (127.0.0.1 only). With --payload the
// reconciliation runs offline against a recorded `GET /quests` body —
// which is also how the tests exercise it (AGENTS.md: no network, no game).
//
// Exit codes (the Python oracle's contract): 0 clean, 1 anomalies
// (missing / re-id'd / blank title / group fallback / quest count /
// extra), 2 on errors or an unreachable bridge.

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/bridge"
	"ftb-questgen/internal/verify"
)

func verifyCmd(args []string) {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `verify — compare the on-disk book with the loaded one

Usage:
  ftb-questgen verify <book-dir> [--payload FILE] [--health FILE] [--json]

Readiness is not correctness: the bridge can report ready while FTB
Quests silently dropped or re-id'd half the merged chapters. The chapters
are joined on `+"`filename`"+`; the report names missing / re-id'd / blank
title / group fallback / quest count / extra. --payload reconciles against
a recorded GET /quests body instead of a live bridge.
`)
		fs.PrintDefaults()
	}
	payloadFile := fs.String("payload", "", "recorded GET /quests body (offline reconciliation)")
	healthFile := fs.String("health", "", "recorded GET /health body (shown in --json output)")
	asJSON := fs.Bool("json", false, "machine-readable output")

	flags, positional := flagsFirst(args, map[string]bool{"payload": true, "health": true})
	if err := fs.Parse(flags); err != nil {
		exitf(2, "verify: %v", err)
	}
	if len(positional) != 1 {
		fs.Usage()
		exitf(2, "flag misuse")
	}
	bookDir := positional[0]
	ftbOnlyDir("verify", bookDir)

	b, err := book.Load(bookDir)
	if err != nil {
		exitf(1, "verify: %v", err)
	}
	disk := verify.DiskChapters(b)

	var rep *verify.Report
	if *payloadFile != "" || *healthFile != "" {
		// Offline reconciliation against recorded payloads.
		rep = &verify.Report{}
		if *payloadFile != "" {
			data, err := os.ReadFile(*payloadFile)
			if err != nil {
				exitf(1, "verify: read payload: %v", err)
			}
			live, err := verify.ParsePayload(data)
			if err != nil {
				exitf(1, "verify: %s: %v", *payloadFile, err)
			}
			rep = verify.Reconcile(disk, live)
		} else {
			// A health file with no payload reconciles against an empty
			// live book — every chapter is missing. That is what the
			// bridge would say if it loaded nothing.
			rep = verify.Reconcile(disk, map[string]verify.LiveChapter{})
		}
		if *healthFile != "" {
			var health map[string]any
			if data, err := os.ReadFile(*healthFile); err != nil {
				exitf(1, "verify: read health: %v", err)
			} else if err := json.Unmarshal(data, &health); err != nil {
				exitf(1, "verify: %s: %v", *healthFile, err)
			}
			rep.Health = health
		}
	} else {
		rep = liveVerify(bookDir, disk)
	}

	if *asJSON {
		out, err := jsonMarshalIndent(rep)
		if err != nil {
			exitf(1, "verify: %v", err)
		}
		fmt.Print(out)
	} else {
		renderVerify(rep)
	}
	if !rep.OK {
		exitCodeFn(1)
	}
}

// liveVerify discovers the bridge and performs the two GETs. Exit-code
// mapping lives here: 2 for "no bridge runtime" and "unreachable", the
// oracle's unreachable tier.
func liveVerify(bookDir string, disk []verify.DiskChapter) *verify.Report {
	cfg, path, err := bridge.Discover(bookDir)
	if path == "" {
		exitf(2, "verify: no bridge runtime above %s (config/ftbquests-bridge/runtime.json)", bookDir)
	}
	if err != nil {
		exitf(2, "verify: %s: %v", path, err)
	}
	health, quests, err := verify.Fetch(cfg, "", &http.Client{Timeout: verify.DefaultTimeout})
	if err != nil {
		exitf(2, "verify: bridge unreachable (%s): %v", path, err)
	}
	live, err := verify.ParsePayload(quests)
	if err != nil {
		exitf(2, "verify: %v", err)
	}
	rep := verify.Reconcile(disk, live)
	rep.Health = health
	return rep
}

// renderVerify prints the reconciliation the way the oracle does.
func renderVerify(rep *verify.Report) {
	if rep.Health != nil {
		fmt.Printf("health: questsLoaded=%v readOnly=%v protocol=%v\n",
			rep.Health["questsLoaded"], rep.Health["readOnly"], rep.Health["protocolVersion"])
	}
	width := 10
	for _, r := range rep.Chapters {
		if len(r.Chapter) > width {
			width = len(r.Chapter)
		}
	}
	for _, r := range rep.Chapters {
		mark := "ok "
		if r.Status != verify.StatusOK {
			mark = "!! "
		}
		line := fmt.Sprintf("  %s%-*s  %-14s disk=%s live=%s", mark, width, r.Chapter, r.Status, r.DiskID, r.LiveID)
		if r.Detail != "" {
			line += "  (" + r.Detail + ")"
		}
		fmt.Println(line)
	}
	for _, e := range rep.Extra {
		fmt.Printf("  !! %-*s  extra  %s\n", width, e.Chapter, e.Detail)
	}
	anomalies := 0
	for _, r := range rep.Chapters {
		if r.Status != verify.StatusOK {
			anomalies++
		}
	}
	fmt.Printf("%d/%d chapter(s) loaded as written; %d anomaly(ies)\n",
		len(rep.Chapters)-anomalies, len(rep.Chapters), anomalies+len(rep.Extra))
	if !rep.OK {
		fmt.Println("hint: missing/re-id'd/blank-title almost always means an id >= 2^63 (ftb_ids.py) or a client that is still running an older book — stop the client, re-check the files, relaunch.")
	}
}
