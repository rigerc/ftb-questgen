package merge

// The live-client check (PLAN §4's portability contract, verbatim):
//
//	probe 127.0.0.1:<port> from runtime.json with a short net.DialTimeout;
//	treat an open port or a runtime.json younger than 120 s as "game running"
//
// The game re-saves the book on exit and would clobber the merge, so the
// merge refuses (Result → error; the CLI exits 3) unless --force. The probe
// replaces the Python tool's pgrep — there is no process list here, ever
// (AGENTS.md #3; CI greps for os/exec).
//
// runtime.json is the quest bridge's per-launch config the pack-b toolchain
// already uses (<minecraft>/config/ftbquests-bridge/runtime.json, fields
// port + token). The book dir does not name its instance, so the search
// walks up from it looking for that path — up to four levels, which covers
// the real layout (<mc>/config/ftbquests/quests) and copies of it.

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"time"

	"ftb-questgen/internal/bridge"
)

// liveFreshWindow is how new a runtime.json may be before "the game is
// running" is assumed even if the port is closed (the bridge's port can be
// momentarily busy at startup; the file's age is the fallback signal).
const liveFreshWindow = 120 * time.Second

// dialTimeout is the short probe window.
const dialTimeout = 300 * time.Millisecond

// liveClient decides whether the target instance's client is running. It
// returns (live, reason). A missing runtime.json is simply "not live" —
// fixture books and books outside an instance have no bridge config.
func liveClient(bookDir string, now func() time.Time) (bool, string) {
	path := findRuntimeJSON(bookDir)
	if path == "" {
		return false, ""
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	ref := now()

	if fi, err := os.Stat(path); err == nil && ref.Sub(fi.ModTime()) < liveFreshWindow {
		return true, fmt.Sprintf("%s was written %s ago — the game re-saves the book on exit and would clobber the merge", path, ref.Sub(fi.ModTime()).Round(time.Second))
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return false, ""
	}
	var cfg struct {
		Port int `json:"port"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil || cfg.Port <= 0 {
		return false, "" // a stale, unparseable config is not a live client
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.Port), dialTimeout)
	if err != nil {
		return false, ""
	}
	conn.Close()
	return true, fmt.Sprintf("bridge port %d on 127.0.0.1 answers — the game re-saves the book on exit and would clobber the merge", cfg.Port)
}

// findRuntimeJSON delegates to internal/bridge (the shared discovery the
// M5 agent recommended hoisting; M8's verify uses the same walk). The
// behavior is unchanged: same path, same four-level walk.
func findRuntimeJSON(bookDir string) string {
	return bridge.FindRuntimeJSON(bookDir)
}
