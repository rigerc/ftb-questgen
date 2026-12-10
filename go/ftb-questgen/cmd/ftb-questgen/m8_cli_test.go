package main

// The M8 subcommand CLI tests: flags, exit codes and --json surface for
// balance, lint and verify (each exercised OFFLINE — fixture books,
// recorded payloads, temp dirs; no bridge, no network).

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	tdBalanceFlagged = filepath.Join("..", "..", "testdata", "balance", "flagged")
	tdBalanceClean   = filepath.Join("..", "..", "testdata", "balance", "clean")
	tdLintClean      = filepath.Join("..", "..", "testdata", "golden", "build", "lang")
	tdLintDefect     = filepath.Join("..", "..", "testdata", "books", "defects", "r13")
	tdVerifyBook     = filepath.Join("..", "..", "testdata", "verify", "book")
	tdPayloads       = filepath.Join("..", "..", "testdata", "verify", "payloads")
)

// callCmd runs one M8 subcommand with both exit hooks stubbed (exitfFn
// and exitCodeFn panic with the code; os.Exit cannot be un-exited) and
// stdout captured. The helper recovers the exit panic.
func callCmd(t *testing.T, fn func([]string), args []string) (code int, stdout string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origOut, origExit, origCode := os.Stdout, exitfFn, exitCodeFn
	os.Stdout = w
	exitfFn = func(code int, format string, args ...any) {
		panic(&exitRecorder{exit: code, msg: ""})
	}
	exitCodeFn = func(code int) {
		panic(&exitRecorder{exit: code, msg: ""})
	}
	defer func() {
		os.Stdout, exitfFn, exitCodeFn = origOut, origExit, origCode
	}()
	done := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()
	defer func() {
		w.Close()
		stdout = <-done
		r.Close()
		if rec := recover(); rec != nil {
			rec2, ok := rec.(*exitRecorder)
			if !ok {
				panic(rec)
			}
			code = rec2.exit
		}
	}()
	fn(args)
	return
}

func TestBalanceCLIExitCodes(t *testing.T) {
	code, out := callCmd(t, balanceCmd, []string{tdBalanceClean})
	if code != 0 {
		t.Errorf("clean book exit = %d, want 0 (report-only: flags never block by default)", code)
	}
	if !strings.Contains(out, "== balance report:") {
		t.Errorf("text output missing the report header: %q", out[:min(60, len(out))])
	}

	code, _ = callCmd(t, balanceCmd, []string{tdBalanceFlagged})
	if code != 0 {
		t.Errorf("flagged book exit = %d, want 0 — balance is report-only (§9)", code)
	}

	code, _ = callCmd(t, balanceCmd, []string{tdBalanceFlagged, "--strict"})
	if code != 1 {
		t.Errorf("flagged book --strict exit = %d, want 1", code)
	}

	code, _ = callCmd(t, balanceCmd, []string{tdBalanceClean, "--strict"})
	if code != 0 {
		t.Errorf("clean book --strict exit = %d, want 0", code)
	}

	code, _ = callCmd(t, balanceCmd, []string{"--policy", "missing.json"})
	if code != 2 {
		t.Errorf("no positional exit = %d, want 2 (flag misuse)", code)
	}

	code, _ = callCmd(t, balanceCmd, []string{tdBalanceClean, "--policy", "missing.json"})
	if code != 1 {
		t.Errorf("unreadable policy exit = %d, want 1", code)
	}

	bad := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(bad, []byte(`{"xp": {"tolerance": 0}}`), 0o644)
	code, _ = callCmd(t, balanceCmd, []string{tdBalanceClean, "--policy", bad})
	if code != 1 {
		t.Errorf("invalid policy exit = %d, want 1", code)
	}
}

func TestBalanceCLIJSON(t *testing.T) {
	code, out := callCmd(t, balanceCmd, []string{tdBalanceFlagged, "--json"})
	if code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
	var rep struct {
		Flags []struct {
			Kind   string `json:"kind"`
			Detail string `json:"detail"`
		} `json:"flags"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("--json output is not JSON: %v", err)
	}
	if len(rep.Flags) != 4 {
		t.Errorf("--json flags = %d, want 4", len(rep.Flags))
	}
}

func TestLintCLI(t *testing.T) {
	code, out := callCmd(t, lintCmd, []string{tdLintClean})
	if code != 0 {
		t.Errorf("clean book exit = %d (out %q), want 0", code, out)
	}
	if !strings.Contains(out, "0 blocking") {
		t.Errorf("clean summary missing: %q", out)
	}

	code, out = callCmd(t, lintCmd, []string{tdLintDefect})
	if code != 1 {
		t.Errorf("defect book exit = %d, want 1 (blocking findings)", code)
	}
	if !strings.Contains(out, "(R13)") {
		t.Errorf("r13 finding missing from %q", out)
	}

	// --strict promotes warns to blocking on the lang golden's TODO-free…
	// the lang golden is TODO-clean, so use the r9 defect fixture.
	code, _ = callCmd(t, lintCmd, []string{filepath.Join("..", "..", "testdata", "books", "defects", "r9"), "--strict"})
	if code != 1 {
		t.Errorf("r9 --strict exit = %d, want 1 (warn promoted)", code)
	}

	// --json: an array of findings with the pinned key set.
	code, out = callCmd(t, lintCmd, []string{tdLintDefect, "--json"})
	if code != 1 {
		t.Fatalf("defect --json exit = %d, want 1", code)
	}
	var findings []map[string]any
	if err := json.Unmarshal([]byte(out), &findings); err != nil {
		t.Fatalf("lint --json output is not an array: %v", err)
	}
	if len(findings) == 0 {
		t.Fatal("lint --json output is empty")
	}
	row := findings[0]
	for _, key := range []string{"rule", "severity", "file", "line", "message"} {
		if _, ok := row[key]; !ok {
			t.Errorf("lint --json row missing %q", key)
		}
	}
}

func TestVerifyCLIExitCodes(t *testing.T) {
	code, out := callCmd(t, verifyCmd, []string{tdVerifyBook, "--payload", filepath.Join(tdPayloads, "clean.json")})
	if code != 0 {
		t.Errorf("clean payload exit = %d, want 0", code)
	}
	if !strings.Contains(out, "3/3 chapter(s) loaded as written") {
		t.Errorf("clean summary = %q", out)
	}

	for _, name := range []string{"missing", "reid", "blank_title", "group_fallback", "quest_count", "extra"} {
		code, _ = callCmd(t, verifyCmd, []string{tdVerifyBook, "--payload", filepath.Join(tdPayloads, name+".json")})
		if code != 1 {
			t.Errorf("%s payload exit = %d, want 1", name, code)
		}
	}

	// --json carries the report; ok=false for an anomaly payload.
	code, out = callCmd(t, verifyCmd, []string{tdVerifyBook, "--payload", filepath.Join(tdPayloads, "reid.json"), "--json"})
	if code != 1 {
		t.Fatalf("reid --json exit = %d, want 1", code)
	}
	var rep struct {
		OK       bool             `json:"ok"`
		Chapters []map[string]any `json:"chapters"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("--json output is not JSON: %v", err)
	}
	if rep.OK || len(rep.Chapters) != 3 {
		t.Errorf("verify --json = ok %v, %d rows", rep.OK, len(rep.Chapters))
	}

	// A book that cannot load exits 1; a book with no bridge runtime above
	// it exits 2 (the unreachable tier) — no network touched.
	code, _ = callCmd(t, verifyCmd, []string{filepath.Join(t.TempDir(), "absent")})
	if code != 1 {
		t.Errorf("unreadable book dir exit = %d, want 1", code)
	}
	code, _ = callCmd(t, verifyCmd, []string{tdBalanceClean})
	if code != 2 {
		t.Errorf("no bridge runtime exit = %d, want 2 (unreachable tier)", code)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
