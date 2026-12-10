package main

// The Questlog target's CLI surface (QUESTLOG-PLAN §5/§6 Q5): flag plumbing,
// the shared --json envelope, exit codes (0 clean, 1 blocking, 2 misuse,
// 3 QL5 cycle) and the honesty-note footer. Offline fixture trees only.

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

var (
	tdQLValid = filepath.Join("..", "..", "testdata", "questlog", "valid")
	tdQLLint  = filepath.Join("..", "..", "testdata", "questlog-lint")
	tdQLItems = filepath.Join(tdQLLint, "items.json")
)

func TestQuestlogLintCLI(t *testing.T) {
	// Clean tree: only the QL4 skip (a warning), the footer honesty note, and
	// exit 0. Flags come after the positional to exercise flagsFirst.
	code, out := callCmd(t, lintCmd, []string{tdQLValid, "--target", "questlog"})
	if code != 0 {
		t.Fatalf("clean tree exit = %d, want 0\n%s", code, out)
	}
	if !strings.Contains(out, "item id check skipped: no item manifest") {
		t.Errorf("missing the QL4 skipped warning:\n%s", out)
	}
	if !strings.Contains(out, "1 finding(s), 0 blocking") {
		t.Errorf("missing the count footer:\n%s", out)
	}
	if !strings.Contains(out, "a clean QL lint is weaker proof") ||
		!strings.Contains(out, "Loaded N quests and M chapters from config.") {
		t.Errorf("missing the honesty-note footer:\n%s", out)
	}

	// QL5 cycle: hard exit 3, distinct from ordinary blocking findings.
	code, out = callCmd(t, lintCmd, []string{
		filepath.Join(tdQLLint, "ql5-cycle"), "--target", "questlog", "--items", tdQLItems,
	})
	if code != 3 {
		t.Fatalf("QL5 cycle exit = %d, want 3\n%s", code, out)
	}
	if !strings.Contains(out, "quest_complete cycle:") {
		t.Errorf("missing the QL5 finding:\n%s", out)
	}

	// Ordinary hard finding: exit 1, and --json prints only the array.
	code, out = callCmd(t, lintCmd, []string{
		filepath.Join(tdQLLint, "ql2-unknown-field"), "--target", "questlog",
		"--items", tdQLItems, "--json",
	})
	if code != 1 {
		t.Fatalf("QL2 exit = %d, want 1\n%s", code, out)
	}
	if strings.Contains(out, "note:") || strings.Contains(out, "finding(s)") {
		t.Errorf("--json leaked the text footer:\n%s", out)
	}
	var rows []struct {
		Rule     string `json:"rule"`
		Severity string `json:"severity"`
		File     string `json:"file"`
		Message  string `json:"message"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("--json output is not a JSON array: %v\n%s", err, out)
	}
	if len(rows) != 1 || rows[0].Rule != "QL2" || rows[0].Severity != "hard" {
		t.Fatalf("unexpected --json rows: %+v", rows)
	}

	// --allow-at-e clears QL10 on its own fixture (the other findings are
	// absent there), so the run exits 0.
	code, out = callCmd(t, lintCmd, []string{
		filepath.Join(tdQLLint, "ql10-at-e"), "--target", "questlog",
		"--items", tdQLItems, "--allow-at-e",
	})
	if code != 0 {
		t.Fatalf("--allow-at-e exit = %d, want 0\n%s", code, out)
	}

	// Unknown target is flag misuse.
	code, _ = callCmd(t, lintCmd, []string{tdQLValid, "--target", "questlog2"})
	if code != 2 {
		t.Errorf("unknown target exit = %d, want 2", code)
	}

	// Missing manifest file: the caller named it, so it is fatal (exit 1).
	code, out = callCmd(t, lintCmd, []string{
		tdQLValid, "--target", "questlog", "--items", filepath.Join(tdQLLint, "nope.json"),
	})
	if code != 1 || !strings.Contains(out, "item manifest") {
		t.Errorf("missing manifest exit = %d, want 1 mentioning the manifest\n%s", code, out)
	}
}
