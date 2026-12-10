package bridge

import (
	"os"
	"path/filepath"
	"testing"
)

// writeRuntime creates a bridge runtime.json the way the game's bridge
// does (fields port + token).
func writeRuntime(t *testing.T, path string, port int) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"port": 25599, "token": "tok"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(path)
}

// TestFindRuntimeJSONWalk mirrors the four-level walk the merge tests pin:
// quests → ftbquests → config → <minecraft>. Discovery is one shared
// walk for merge and verify — it lives here so the two cannot drift.
func TestFindRuntimeJSONWalk(t *testing.T) {
	mc := t.TempDir()
	writeRuntime(t, filepath.Join(mc, "config", "ftbquests-bridge", "runtime.json"), 25599)

	real := filepath.Join(mc, "config", "ftbquests", "quests")
	if got := FindRuntimeJSON(real); got != filepath.Join(mc, "config", "ftbquests-bridge", "runtime.json") {
		t.Errorf("real layout: found %q", got)
	}
	// A copy one level deeper (merge --out copies) still finds it.
	deep := filepath.Join(mc, "config", "ftbquests", "quests", "pre-merge-x")
	if got := FindRuntimeJSON(deep); got == "" {
		t.Error("four levels up: not found")
	}
	// Five levels up is beyond the walk.
	if got := FindRuntimeJSON(filepath.Join(deep, "deeper", "still")); got != "" {
		t.Errorf("beyond four levels: found %q", got)
	}
	// A fixture book outside an instance has no bridge config.
	if got := FindRuntimeJSON(t.TempDir()); got != "" {
		t.Errorf("no-instance book: found %q", got)
	}
}

func TestDiscoverReadsConfig(t *testing.T) {
	mc := t.TempDir()
	writeRuntime(t, filepath.Join(mc, "config", "ftbquests-bridge", "runtime.json"), 25599)
	book := filepath.Join(mc, "config", "ftbquests", "quests")

	cfg, path, err := Discover(book)
	if err != nil {
		t.Fatal(err)
	}
	if path == "" || cfg.Port != 25599 || cfg.Token != "tok" {
		t.Errorf("discover = %+v at %q, want port 25599 token tok", cfg, path)
	}
}

func TestDiscoverNoRuntime(t *testing.T) {
	cfg, path, err := Discover(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if path != "" || cfg.Port != 0 {
		t.Errorf("no-runtime discover = %+v at %q, want zero", cfg, path)
	}
}

func TestReadConfigErrors(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "runtime.json")
	if err := os.WriteFile(bad, []byte(`{"port": 0, "token": "t"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadConfig(bad); err == nil {
		t.Error("a portless runtime.json is not a bridge config")
	}
	if err := os.WriteFile(bad, []byte(`not json`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadConfig(bad); err == nil {
		t.Error("unparseable runtime.json must error")
	}
}
