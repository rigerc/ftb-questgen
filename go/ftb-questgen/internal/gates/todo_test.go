package gates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestR9TODOProseIsWarn pins the M4 acceptance: TODO:<key> prose tokens that
// reach a book are flagged WARN by R9 (they ride the templating-residue
// rule; R20 is taken by the silent-task-type rule). Draft books carry them
// by design — the emitter's build emits them deliberately — so the flag
// must be advisory, and every token must flag.
func TestR9TODOProseIsWarn(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "chapters", "draft.snbt"), `{
		filename: "draft"
		id: "2A2A2A2A2A2A2A2A"
		quests: [
			{
				id: "2B2B2B2B2B2B2B2B"
				description: ["TODO:examplemod.ore_sample.desc" "Real prose here."]
				title: "First"
				tasks: [{ id: "2C2C2C2C2C2C2C2C" type: "checkmark" }]
				x: 0.0d
				y: 0.0d
			}
		]
	}`)

	findings := lintDir(t, dir)
	var warns, hards int
	for _, f := range findings {
		if f.Rule != R9 {
			continue // other rules (R3 lang titles etc.) are not this test's subject
		}
		if f.Severity == Hard {
			hards++
		} else {
			warns++
		}
		if !strings.Contains(f.Message, "TODO:examplemod.ore_sample.desc") {
			t.Errorf("TODO finding must name the token: %s", f)
		}
	}
	if hards != 0 {
		t.Errorf("TODO prose must be WARN, got %d hard findings", hards)
	}
	if warns != 1 {
		t.Errorf("one token → one finding, got %d", warns)
	}
}

// TestR9TODOInLang: the lang file is scanned too (the Python oracle scans
// chapters + lang for residue).
func TestR9TODOInLang(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "chapters", "draft.snbt"), `{
		filename: "draft"
		id: "2A2A2A2A2A2A2A2A"
		quests: [
			{
				id: "1C1C1C1C1C1C1C1C"
				tasks: [{ id: "2C2C2C2C2C2C2C2C" type: "checkmark" }]
				x: 0.0d
				y: 0.0d
			}
		]
	}`)
	write(t, filepath.Join(dir, "lang", "en_us.snbt"), `{
		quest.1C1C1C1C1C1C1C1C.title: "Start"
		quest.1C1C1C1C1C1C1C1C.quest_desc: ["TODO:draft.quest_desc"]
	}`)

	findings := lintDir(t, dir)
	found := false
	for _, f := range findings {
		if f.Rule == R9 && f.Severity == Warn && strings.Contains(f.Message, "TODO:draft.quest_desc") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a WARN R9 finding for the lang TODO token, got:\n%v", findings)
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func lintDir(t *testing.T, dir string) []Finding {
	t.Helper()
	findings, err := LintDir(dir)
	if err != nil {
		t.Fatalf("LintDir: %v", err)
	}
	return findings
}
