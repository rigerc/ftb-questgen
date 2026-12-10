package main

// CLI tests for the M7 subcommands (scan, generate, spec check, pack
// manifest build). The fixture jars are built at test time with
// archive/zip (a minimal version of the pack-package fixture — test
// helpers do not ship across packages).

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ftb-questgen/internal/pack"
	"ftb-questgen/internal/spec"
)

// cliFixturePack writes a tiny two-jar pack and returns the mods dir.
func cliFixturePack(t *testing.T) string {
	t.Helper()
	return writeCLIPack(t, t.TempDir(), map[string]map[string]string{
		"testcore-1.0.0.jar": {
			"assets/testcore/lang/en_us.json": `{"item.testcore.plate": "Plate", "item.testcore.press": "Press"}`,
			"data/testcore/recipes/plate.json": `{"type":"minecraft:crafting_shaped","pattern":["I"],` +
				`"key":{"I":{"item":"minecraft:iron_ingot"}},` +
				`"result":{"id":"testcore:plate","count":1}}`,
			"data/testcore/recipes/press.json": `{"type":"minecraft:crafting_shaped","pattern":["P"],` +
				`"key":{"P":{"item":"testcore:plate"}},` +
				`"result":{"id":"testcore:press","count":1}}`,
		},
		"broken-1.0.0.jar": nil, // corrupt: garbage bytes
	})
}

func writeCLIPack(t *testing.T, dir string, jars map[string]map[string]string) string {
	t.Helper()
	mods := filepath.Join(dir, "mods")
	if err := os.MkdirAll(mods, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, entries := range jars {
		var buf bytes.Buffer
		if name == "broken-1.0.0.jar" {
			buf.WriteString("not a zip")
		} else {
			zw := zip.NewWriter(&buf)
			for path, content := range entries {
				f, err := zw.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.Write([]byte(content)); err != nil {
					t.Fatal(err)
				}
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(mods, name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return mods
}

// captureStdout runs fn with stdout swapped for a pipe and returns what
// it printed.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()
	fn()
	w.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// TestGenerateCmdWritesSpec: the happy path — generate writes a spec
// that spec check accepts with prose warnings only (the acceptance's
// CLI-level contract).
func TestGenerateCmdWritesSpec(t *testing.T) {
	mods := cliFixturePack(t)
	out := filepath.Join(t.TempDir(), "spec")
	stdout := captureStdout(t, func() {
		generateCmd([]string{"--pack", mods, "--mod", "testcore", "--out", out})
	})
	specPath := filepath.Join(out, "testcore.json")
	data, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("generate wrote no spec: %v (stdout: %s)", err, stdout)
	}
	if !strings.Contains(stdout, "this is a draft") {
		t.Errorf("stdout = %q, want the draft note", stdout)
	}

	// spec check on the generated spec, against the same pack's jars.
	checkOut := captureStdout(t, func() {
		specCheckCmd([]string{specPath, "--mods", mods})
	})
	if !strings.Contains(checkOut, "spec is valid") {
		t.Errorf("spec check output = %q", checkOut)
	}
	if strings.Contains(checkOut, "not in jars:") {
		t.Errorf("spec check flagged unknown items in a generated spec: %q", checkOut)
	}
	if !strings.Contains(checkOut, "TODO:<key>") {
		t.Errorf("spec check output = %q, want the prose-placeholder warning", checkOut)
	}

	// The written file decodes and validates.
	sp, err := spec.Decode(data)
	if err != nil {
		t.Fatalf("written spec does not decode: %v", err)
	}
	if errs := spec.Validate(sp); len(errs) > 0 {
		t.Errorf("written spec does not validate: %v", errs)
	}
}

// TestGenerateCmdCycleExits: a cyclic pack fails generation with exit 1
// naming the cycle (three items — a two-item cycle is a storage pair
// and is pruned, see gen's TestGenerateReciprocalPruned).
func TestGenerateCmdCycleExits(t *testing.T) {
	mods := writeCLIPack(t, t.TempDir(), map[string]map[string]string{
		"cycmod-1.0.0.jar": {
			"assets/cycmod/lang/en_us.json": `{"item.cycmod.a": "A", "item.cycmod.b": "B", "item.cycmod.c": "C"}`,
			"data/cycmod/recipes/a.json": `{"type":"minecraft:crafting_shapeless",` +
				`"ingredients":[{"item":"cycmod:b"}],"result":{"id":"cycmod:a","count":1}}`,
			"data/cycmod/recipes/b.json": `{"type":"minecraft:crafting_shapeless",` +
				`"ingredients":[{"item":"cycmod:c"}],"result":{"id":"cycmod:b","count":1}}`,
			"data/cycmod/recipes/c.json": `{"type":"minecraft:crafting_shapeless",` +
				`"ingredients":[{"item":"cycmod:a"}],"result":{"id":"cycmod:c","count":1}}`,
		},
	})
	code, stderr := captureExit(t, func() {
		generateCmd([]string{"--pack", mods, "--mod", "cycmod", "--out", filepath.Join(t.TempDir(), "spec")})
	})
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr, "dependency cycle") {
		t.Errorf("stderr = %q, want the cycle error", stderr)
	}
}

// TestSpecCheckWarnsOnUnknownItem: an unknown item id in a spec is a
// WARN naming it, never a failure (§1.7).
func TestSpecCheckWarnsOnUnknownItem(t *testing.T) {
	mods := cliFixturePack(t)
	specJSON := `{
		"schema": "questgen-spec/1",
		"chapters": [{
			"filename": "test",
			"quests": [{
				"id": "q1",
				"tasks": [{"type": "item", "item": {"id": "typo:missing_item", "count": 1}}],
				"rewards": [{"type": "xp", "xp": 50}]
			}]
		}]
	}`
	path := filepath.Join(t.TempDir(), "spec.json")
	if err := os.WriteFile(path, []byte(specJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() {
		specCheckCmd([]string{path, "--mods", mods})
	})
	if !strings.Contains(out, "spec is valid") {
		t.Errorf("unknown items must not fail the check: %q", out)
	}
	if !strings.Contains(out, "typo:missing_item") {
		t.Errorf("warning must name the unknown id: %q", out)
	}
	if !strings.Contains(out, "jars:") {
		t.Errorf("the check must say which source ran: %q", out)
	}
}

// TestSpecCheckStructuralErrorExits: an invalid spec exits 1.
func TestSpecCheckStructuralErrorExits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spec.json")
	if err := os.WriteFile(path, []byte(`{"chapters": "no"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stderr := captureExit(t, func() {
		specCheckCmd([]string{path})
	})
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if stderr == "" {
		t.Error("expected an error message")
	}
}

// TestPackManifestBuildCmd: the manifest is written, readable, and the
// corrupt jar only warns.
func TestPackManifestBuildCmd(t *testing.T) {
	mods := cliFixturePack(t)
	out := filepath.Join(t.TempDir(), "items.json")
	outStd := captureStdout(t, func() {
		packManifestBuildCmd([]string{mods, "-o", out})
	})
	man, err := pack.ReadItemManifest(out)
	if err != nil {
		t.Fatalf("manifest unreadable: %v", err)
	}
	known := man.KnownIDs()
	if !known["testcore:plate"] || !known["minecraft:iron_ingot"] {
		t.Errorf("manifest missing expected ids (stdout: %s)", outStd)
	}
	if known["broken-1.0.0.jar"] {
		t.Error("manifest must not invent ids")
	}
}

// TestScanCmdSummary: scan prints the run record including the corrupt
// jar's warning.
func TestScanCmdSummary(t *testing.T) {
	mods := cliFixturePack(t)
	out := captureStdout(t, func() {
		scanCmd([]string{"--mods", mods})
	})
	// The corrupt jar warns and yields no record: 1 readable jar.
	for _, want := range []string{"jars: 1 scanned", "items: 3", "recipes: 2", "broken-1.0.0.jar"} {
		if !strings.Contains(out, want) {
			t.Errorf("scan output missing %q:\n%s", want, out)
		}
	}
}

// TestScanCmdJSONReady: --json-ready emits stable keys.
func TestScanCmdJSONReady(t *testing.T) {
	mods := cliFixturePack(t)
	out := captureStdout(t, func() {
		scanCmd([]string{"--mods", mods, "--json-ready"})
	})
	for _, want := range []string{`"jars": 1`, `"items": 3`, `"recipes": 2`, `"nested_jars": 0`} {
		if !strings.Contains(out, want) {
			t.Errorf("json output missing %q:\n%s", want, out)
		}
	}
}

// TestRewardMultiplier pins the --reward scales and the override.
func TestRewardMultiplier(t *testing.T) {
	for _, tc := range []struct {
		name string
		mult float64
		want float64
	}{
		{"lean", 0, 0.5}, {"standard", 0, 1}, {"generous", 0, 2}, {"", 0, 1},
		{"standard", 3, 3}, // --reward-mult overrides the named scale
	} {
		got, err := rewardMultiplier(tc.name, tc.mult)
		if err != nil || got != tc.want {
			t.Errorf("rewardMultiplier(%q, %g) = %g, %v; want %g", tc.name, tc.mult, got, err, tc.want)
		}
	}
	if _, err := rewardMultiplier("huge", 0); err == nil {
		t.Error("unknown scale must error")
	}
	if _, err := rewardMultiplier("lean", -1); err == nil {
		t.Error("negative --reward-mult must error")
	}
}

// TestResolveContentDir: a pack root resolves to its mods dir; a mods
// dir is used as-is.
func TestResolveContentDir(t *testing.T) {
	mods := cliFixturePack(t)
	root := filepath.Dir(mods)
	rec, err := pack.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := resolveContentDir(root, rec); got != mods {
		t.Errorf("root resolved to %q, want %q", got, mods)
	}
	if got := resolveContentDir(mods, rec); got != mods {
		t.Errorf("mods dir resolved to %q, want itself", got)
	}
}
