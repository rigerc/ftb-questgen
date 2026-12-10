package main

// The FTB-only guard (QUESTLOG-PLAN.md §1 Deploy, §6 Q6): merge, layout,
// balance and verify are FTB SNBT-book operations. When one is handed a
// Questlog staging tree (build --target questlog's output, or the game's
// config/questlog directory), it refuses with a pointer at the questlog
// path instead of misreading JSON as SNBT.
//
// Detection is structural (the same rule PLAN.md §1.1 applies to book
// format detection — look at the files, not a flag): a staging tree has a
// quests/ directory (nothing in an FTB book does) or a chapters/ directory
// holding .json and no .snbt chapters. An FTB book has chapters/*.snbt (and
// data.snbt), so the two shapes cannot be confused.

import (
	"os"
	"path/filepath"
	"strings"
)

// isQuestlogStaging reports whether dir looks like a Questlog staging tree.
func isQuestlogStaging(dir string) bool {
	if fi, err := os.Stat(filepath.Join(dir, "quests")); err == nil && fi.IsDir() {
		return true
	}
	entries, err := os.ReadDir(filepath.Join(dir, "chapters"))
	if err != nil {
		return false
	}
	var jsonChapters, snbtChapters int
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".json":
			jsonChapters++
		case ".snbt":
			snbtChapters++
		}
	}
	return jsonChapters > 0 && snbtChapters == 0
}

// ftbOnlyDir refuses a Questlog staging tree on one of the FTB-only
// commands. cmd is the subcommand name for the message.
func ftbOnlyDir(cmd, dir string) {
	if isQuestlogStaging(dir) {
		exitf(1, "%s: %s is a Questlog staging tree; %s is FTB-only — validate it with: ftb-questgen lint --target questlog %s", cmd, dir, cmd, dir)
	}
}
