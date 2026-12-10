package main

// The merge CLI surface: flag wiring, exit codes (0 merged, 1 refusal, 2
// misuse, 3 live client), and the printed report. The library behavior is
// internal/merge's; these tests pin the dispatch and the flag mapping.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mergeFixture(name string) string {
	return filepath.Join("..", "..", "testdata", "books", "merge", name)
}

func TestMergeCLIMerges(t *testing.T) {
	out := filepath.Join(t.TempDir(), "merged")
	code, msg := callMergeCmd(t, []string{mergeFixture("host-crlf-tables"), mergeFixture("donor-reuse"), "--out", out})
	if code != 0 {
		t.Fatalf("merge exit = %d (%s), want 0", code, msg)
	}
	if _, err := os.Stat(filepath.Join(out, "chapters", "kit_user.snbt")); err != nil {
		t.Errorf("the merged chapter must exist: %v", err)
	}
}

func TestMergeCLIRefusals(t *testing.T) {
	// exit 1: the table collision (an error, not a live client)
	out := filepath.Join(t.TempDir(), "never")
	code, msg := callMergeCmd(t, []string{mergeFixture("host-crlf-tables"), mergeFixture("donor-collision"), "--out", out})
	if code != 1 {
		t.Errorf("collision exit = %d, want 1", code)
	}
	for _, want := range []string{"2297E2492DE046DA", "differ in content"} {
		if !strings.Contains(msg, want) {
			t.Errorf("collision message %q misses %q", msg, want)
		}
	}

	// exit 2: flag misuse (missing --out)
	code, _ = callMergeCmd(t, []string{mergeFixture("host-crlf-tables"), mergeFixture("donor-reuse")})
	if code != 2 {
		t.Errorf("missing --out exit = %d, want 2", code)
	}

	// exit 3: the live client (a fresh runtime.json carries it; port 1 is
	// closed in tests)
	mc := t.TempDir()
	bookDir := filepath.Join(mc, "config", "ftbquests", "quests")
	if err := copyTreeCLI(mergeFixture("host-crlf-tables"), bookDir); err != nil {
		t.Fatal(err)
	}
	runtime := filepath.Join(mc, "config", "ftbquests-bridge", "runtime.json")
	if err := os.MkdirAll(filepath.Dir(runtime), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runtime, []byte(`{"port": 1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, msg = callMergeCmd(t, []string{bookDir, mergeFixture("donor-reuse"), "--out", filepath.Join(t.TempDir(), "x")})
	if code != 3 || !strings.Contains(msg, "client is running") {
		t.Errorf("live-client exit = %d msg = %q, want 3 naming the running client", code, msg)
	}

	// --force overrides → exit 0
	code, msg = callMergeCmd(t, []string{bookDir, mergeFixture("donor-reuse"), "--out", filepath.Join(t.TempDir(), "y"), "--force"})
	if code != 0 {
		t.Errorf("forced exit = %d (%s), want 0", code, msg)
	}
}

// callMergeCmd runs mergeCmd with exitf stubbed to a panic carrying the exit
// code — os.Exit cannot be un-exited, so the stub stops the flow the same
// way; the helper recovers it. No exitf call means success (code 0).
func callMergeCmd(t *testing.T, args []string) (code int, msg string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			rec, ok := r.(*exitRecorder)
			if !ok {
				panic(r)
			}
			code, msg = rec.exit, rec.msg
		}
	}()
	orig := exitfFn
	exitfFn = func(code int, format string, args ...any) {
		panic(&exitRecorder{exit: code, msg: fmt.Sprintf(format, args...)})
	}
	defer func() { exitfFn = orig }()
	mergeCmd(args)
	return 0, ""
}

type exitRecorder struct {
	exit int
	msg  string
}

// copyTreeCLI keeps the helper name distinct from internal/merge's.
func copyTreeCLI(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
}
