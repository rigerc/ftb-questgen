package main

// Exit interception for command-level failure tests: the commands exit
// through exitf, whose exitHook is replaced here so the test process
// survives and the exit code + stderr can be asserted (CI forbids
// subprocesses — this codebase never shells out).

import (
	"bytes"
	"os"
	"testing"
)

type testExit struct{ code int }

func captureExit(t *testing.T, fn func()) (code int, stderr string) {
	t.Helper()
	oldHook := exitHook
	oldStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	exitHook = func(c int) { panic(testExit{c}) }
	os.Stderr = w
	defer func() {
		exitHook = oldHook
		os.Stderr = oldStderr
		w.Close()
		var buf bytes.Buffer
		buf.ReadFrom(r)
		stderr = buf.String()
	}()
	defer func() {
		if rec := recover(); rec != nil {
			e, ok := rec.(testExit)
			if !ok {
				panic(rec)
			}
			code = e.code
		}
	}()
	fn()
	return -1, stderr // fn returned without exiting: no error path taken
}
