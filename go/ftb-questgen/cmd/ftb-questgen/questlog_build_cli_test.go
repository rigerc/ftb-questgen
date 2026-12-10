package main

// QL6's end-to-end contract (QUESTLOG-PLAN §6 Q6, §10): build --target
// questlog emits a staging tree byte-identical to the committed emit golden,
// the tree lints clean under lint --target questlog, the FTB-only flags are
// refused on a questlog build, and the four FTB-only commands refuse a
// staging tree with a pointer at the questlog path. Offline fixtures only.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	tdQLSpec   = filepath.Join("..", "..", "testdata", "specs", "questlog", "valid.json")
	tdQLGolden = filepath.Join("..", "..", "testdata", "questlog", "valid")
)

// treeMap reads dir into rel-path -> bytes, directories skipped. The
// relative paths are lowercased for the comparison keys? No — exact paths,
// case included: a case-insensitive collision is an emit error, not a
// silent equality here.
func treeMap(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return out
}

func assertSameTree(t *testing.T, wantDir, gotDir string) {
	t.Helper()
	want, got := treeMap(t, wantDir), treeMap(t, gotDir)
	for rel, data := range want {
		gdata, ok := got[rel]
		if !ok {
			t.Errorf("built tree is missing %s", rel)
			continue
		}
		if string(data) != string(gdata) {
			t.Errorf("%s differs from the golden\n--- golden\n%s\n--- built\n%s", rel, data, gdata)
		}
	}
	for rel := range got {
		if _, ok := want[rel]; !ok {
			t.Errorf("built tree has an unexpected file %s", rel)
		}
	}
}

func TestQuestlogBuildCLIEndToEnd(t *testing.T) {
	out := t.TempDir()
	code, stdout := callCmd(t, buildCmd, []string{
		"--spec", tdQLSpec, "--out", out, "--target", "questlog",
	})
	if code != 0 {
		t.Fatalf("build exit = %d, want 0\n%s", code, stdout)
	}
	if !strings.Contains(stdout, "questlog staging tree") {
		t.Errorf("missing the staging-tree note:\n%s", stdout)
	}

	// Byte-identical to the committed emit golden (the same tree
	// internal/emit's own tests pin).
	assertSameTree(t, tdQLGolden, out)

	// The built tree lints clean (only the expected QL4-skip note; no
	// manifest given).
	code, stdout = callCmd(t, lintCmd, []string{out, "--target", "questlog"})
	if code != 0 {
		t.Fatalf("lint of the built tree exit = %d, want 0\n%s", code, stdout)
	}
	if !strings.Contains(stdout, "1 finding(s), 0 blocking") {
		t.Errorf("missing the count footer:\n%s", stdout)
	}
}

func TestQuestlogBuildRefusesFTBOnlyFlags(t *testing.T) {
	out := t.TempDir()
	code, stderr := captureExit(t, func() {
		buildCmd([]string{"--spec", tdQLSpec, "--out", out, "--target", "questlog", "--format", "1.20"})
	})
	if code != 2 {
		t.Fatalf("--format on a questlog build exit = %d, want 2\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "--format/--module are FTB-only") {
		t.Errorf("missing the refusal message:\n%s", stderr)
	}

	code, stderr = captureExit(t, func() {
		buildCmd([]string{"--spec", tdQLSpec, "--out", out, "--target", "questlog", "--module", "0x71"})
	})
	if code != 2 {
		t.Fatalf("--module on a questlog build exit = %d, want 2\n%s", code, stderr)
	}
}

func TestFTBOnlyCommandsRefuseQuestlogStaging(t *testing.T) {
	// The committed golden IS a built staging tree.
	for _, tc := range []struct {
		name string
		call func([]string)
		args func(dir string) []string
	}{
		{"layout", layoutCmd, func(dir string) []string { return []string{dir} }},
		{"balance", balanceCmd, func(dir string) []string { return []string{dir} }},
		{"verify", verifyCmd, func(dir string) []string { return []string{dir} }},
		{"merge", mergeCmd, func(dir string) []string {
			return []string{dir, dir, "--out", filepath.Join(t.TempDir(), "out")}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stderr := captureExit(t, func() { tc.call(tc.args(tdQLGolden)) })
			if code != 1 {
				t.Fatalf("%s exit = %d, want 1\n%s", tc.name, code, stderr)
			}
			if !strings.Contains(stderr, "is a Questlog staging tree") ||
				!strings.Contains(stderr, "lint --target questlog") {
				t.Errorf("missing the FTB-only refusal message:\n%s", stderr)
			}
		})
	}
}

// An FTB book must NOT be misdetected as a staging tree: the guard is
// structural (quests/ dir, or chapters/*.json without *.snbt), so the FTB
// fixtures keep working.
func TestFTBOnlyGuardDoesNotCatchFTBBooks(t *testing.T) {
	for _, dir := range []string{tdQLLint, tdBalanceClean, tdBalanceFlagged} {
		if _, err := os.Stat(dir); err != nil {
			continue // fixture not present in this tree layout
		}
		code, stdout := callCmd(t, layoutCmd, []string{dir})
		if code == 1 && strings.Contains(stdout, "Questlog staging tree") {
			t.Errorf("%s was misdetected as a Questlog staging tree", dir)
		}
	}
}
