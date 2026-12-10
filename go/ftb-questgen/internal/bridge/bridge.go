// Package bridge owns the quest-bridge discovery that more than one
// subcommand needs (the M5 agent's recommendation, landed with M8's
// verify): finding and reading the bridge's per-launch runtime.json.
//
// runtime.json lives at <minecraft>/config/ftbquests-bridge/runtime.json
// with fields `port` and `token`. The book directory does not name its
// instance, so discovery walks up from it — at most four levels, which
// covers the real layout (<mc>/config/ftbquests/quests) and copies of it.
//
// merge's live check (internal/merge/livecheck.go) uses FindRuntimeJSON;
// verify uses Discover for its two GETs. Neither re-implements the walk.
package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Config is the runtime.json content verify needs to talk to the bridge.
type Config struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// RuntimeRelPath is the bridge config's path relative to the instance's
// minecraft directory, e.g. config/ftbquests-bridge/runtime.json on unix.
var RuntimeRelPath = filepath.Join("config", "ftbquests-bridge", "runtime.json")

// FindRuntimeJSON walks up from the book dir looking for the bridge
// config, at most four levels (the real layout is three: quests →
// ftbquests → config → <minecraft>). Returns "" when there is none —
// fixture books and books outside an instance have no bridge config.
func FindRuntimeJSON(bookDir string) string {
	dir := filepath.Clean(bookDir)
	for i := 0; i <= 4; i++ {
		path := filepath.Join(dir, RuntimeRelPath)
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
			return path
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// Discover finds runtime.json from the book dir and reads it. The bool is
// false (config zero) when the book has no bridge config anywhere above
// it; a config that exists but does not parse is an error.
func Discover(bookDir string) (Config, string, error) {
	path := FindRuntimeJSON(bookDir)
	if path == "" {
		return Config{}, "", nil
	}
	cfg, err := ReadConfig(path)
	if err != nil {
		return Config{}, path, err
	}
	return cfg, path, nil
}

// ReadConfig parses a runtime.json file. A missing port means the config
// cannot name a bridge; the token may be empty.
func ReadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	if cfg.Port <= 0 {
		return Config{}, os.ErrInvalid // wrapped with context by the caller
	}
	return cfg, nil
}
