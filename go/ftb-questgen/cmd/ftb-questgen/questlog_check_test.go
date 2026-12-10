package main

// Questlog-target CLI tests for `spec check --target` (QUESTLOG-PLAN.md §6
// Q2). The pre-existing M7/M9 spec-check tests are untouched: they cover the
// FTB default and must keep passing byte-for-byte.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	tdQuestlogValid  = filepath.Join("..", "..", "testdata", "specs", "questlog", "valid.json")
	tdFTBSpecExample = filepath.Join("..", "..", "testdata", "specs", "twenty_quests.json")
)

// TestSpecCheckQuestlogTarget: --target questlog accepts the questlog
// fixture, and the fixture's own marker means the flag is optional.
func TestSpecCheckQuestlogTarget(t *testing.T) {
	for _, args := range [][]string{
		{tdQuestlogValid, "--target", "questlog"},
		{tdQuestlogValid},
	} {
		out := captureStdout(t, func() {
			code, stderr := captureExit(t, func() { specCheckCmd(args) })
			if code != -1 {
				t.Errorf("%v exited %d: %s", args, code, stderr)
			}
		})
		if want := "spec is valid"; !strings.Contains(out, want) {
			t.Errorf("%v output = %q, want %q", args, out, want)
		}
	}
}

// TestSpecCheckTargetMismatchIsFatal: an explicit target that disagrees with
// the document's marker is an error in both directions (one target per spec).
func TestSpecCheckTargetMismatchIsFatal(t *testing.T) {
	cases := [][]string{
		{tdQuestlogValid, "--target", "ftb"},
		{tdFTBSpecExample, "--target", "questlog"},
	}
	for _, args := range cases {
		code, stderr := captureExit(t, func() { specCheckCmd(args) })
		if code != 1 {
			t.Errorf("%v exit = %d, want 1 (stderr %q)", args, code, stderr)
		}
		if !strings.Contains(stderr, "does not match the requested target") &&
			!strings.Contains(stderr, "--target") && !strings.Contains(stderr, "unknown field") {
			t.Errorf("%v stderr = %q, want a target-mismatch explanation", args, stderr)
		}
	}
}

// TestSpecCheckBadTargetFlag: the flag only accepts the two target names.
func TestSpecCheckBadTargetFlag(t *testing.T) {
	code, stderr := captureExit(t, func() {
		specCheckCmd([]string{tdQuestlogValid, "--target", "fty"})
	})
	if code != 2 {
		t.Errorf("exit = %d, want 2 (stderr %q)", code, stderr)
	}
	if !strings.Contains(stderr, `--target "fty"`) {
		t.Errorf("stderr = %q", stderr)
	}
}

// TestSpecCheckQuestlogWarning: the deprecated `order` alias is a warning,
// not a failure, and the CLI prints it.
func TestSpecCheckQuestlogWarning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "order.json")
	doc := `{
		"target": "questlog",
		"chapters": [{"filename": "a", "quests": [{
			"id": "q", "order": 5,
			"objectives": [{"type": "questlog:item_obtain", "item": "minecraft:apple"}]
		}]}]
	}`
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() {
		if code, stderr := captureExit(t, func() { specCheckCmd([]string{path}) }); code != -1 {
			t.Errorf("exit = %d: %s", code, stderr)
		}
	})
	if !strings.Contains(out, "warning(s)") || !strings.Contains(out, `"order" is deprecated`) {
		t.Errorf("output = %q, want the departure warning", out)
	}
}
