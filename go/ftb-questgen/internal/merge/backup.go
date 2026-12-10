package merge

// Backups (§6.9): "Backups outside the book, UTC timestamped, numeric
// suffix on collision; data.snbt is never written by merge."
//
// The backup directory is a SIBLING of the out book —
// <out>.pre-merge-<YYYYMMDD-HHMMSS>[-<n>] — never inside the book, where
// stray .snbt files confuse reviews and lint runs (fixes doc B3). It holds:
//
//   - the pre-merge bytes of every file the merge will overwrite
//     (chapter_groups.snbt, the touched lang files);
//   - the donor chapters being added (provenance, as the oracle does).
//
// The stamp is UTC (AGENTS.md #4); two merges within the same second get -2,
// -3, … so they never collide. Options.Now injects the clock so tests are
// deterministic.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// makeBackup creates the backup directory and copies the given file sets.
// overwritten are out-book-relative paths copied from the OUT book's
// pre-merge bytes; added are absolute paths (donor chapters) copied under
// their own names.
func makeBackup(out string, now func() time.Time, overwritten []string, added map[string]string) (string, error) {
	if now == nil {
		now = func() time.Time { return time.Now() }
	}
	stamp := now().UTC().Format("20060102-150405")
	base := filepath.Base(out)
	backup := filepath.Join(filepath.Dir(out), base+".pre-merge-"+stamp)
	suffix := 1
	for {
		if _, err := os.Stat(backup); os.IsNotExist(err) {
			break
		}
		suffix++
		backup = filepath.Join(filepath.Dir(out), fmt.Sprintf("%s.pre-merge-%s-%d", base, stamp, suffix))
	}
	if err := os.MkdirAll(backup, 0o755); err != nil {
		return "", err
	}
	if len(added) > 0 {
		if err := os.MkdirAll(filepath.Join(backup, "chapters"), 0o755); err != nil {
			return "", err
		}
	}

	sort.Strings(overwritten)
	for _, rel := range overwritten {
		data, err := os.ReadFile(filepath.Join(out, rel))
		if err != nil {
			return "", err
		}
		dst := filepath.Join(backup, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return "", err
		}
	}
	stems := make([]string, 0, len(added))
	for stem := range added {
		stems = append(stems, stem)
	}
	sort.Strings(stems)
	for _, stem := range stems {
		data, err := os.ReadFile(added[stem])
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(backup, "chapters", stem+".snbt"), data, 0o644); err != nil {
			return "", err
		}
	}
	return backup, nil
}
