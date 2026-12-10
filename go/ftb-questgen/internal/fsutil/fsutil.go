// Package fsutil owns every byte that reaches disk for a book: atomic writes,
// per-file newline detection, case-collision checks and temp directories.
//
// Portability contract (PLAN.md §4, AGENTS.md #4): filepath joins only, no
// symlinks, atomic write via a temp file in the SAME directory followed by
// os.Rename (replaces on Windows, fails across filesystems), no hardcoded
// paths, explicit newline bytes (never fmt.Fprintln for book files).
package fsutil

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// WriteFileAtomic writes data to path so that readers only ever see a
// complete file: the bytes go to a temp file created in path's own directory
// (same filesystem, so the rename is atomic and works on Windows), then the
// temp file is renamed over path. The temp file is removed if anything fails.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir, base := filepath.Split(filepath.Clean(path))
	if dir == "" {
		dir = "."
	}
	f, err := os.CreateTemp(dir, base+".tmp-*")
	if err != nil {
		return fmt.Errorf("fsutil: temp file for %s: %w", path, err)
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("fsutil: write %s: %w", path, err)
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("fsutil: chmod %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("fsutil: close %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("fsutil: rename %s over %s: %w", tmp, path, err)
	}
	return nil
}

// Newline is an explicit line-ending byte sequence. Book files never get
// implicit endings from fmt.Fprintln or bufio — endings are data (PLAN.md §6.4).
type Newline string

const (
	NewlineLF   Newline = "\n"
	NewlineCRLF Newline = "\r\n"
)

// DetectNewline reports the majority line ending of a single file's bytes —
// per file, not per line (PLAN.md §6.4). A tie goes to LF, which is the
// neutral default for new content. It returns "" when the data contains no
// line break at all, so callers can pick their own default.
func DetectNewline(data []byte) Newline {
	var lf, crlf int
	for i := 0; i < len(data); i++ {
		if data[i] == '\n' {
			lf++
		}
	}
	for i := 0; i+1 < len(data); i++ {
		if data[i] == '\r' && data[i+1] == '\n' {
			crlf++
		}
	}
	switch {
	case lf == 0 && crlf == 0:
		return ""
	case crlf > lf-crlf:
		return NewlineCRLF
	default:
		return NewlineLF
	}
}

// CheckCaseCollisions verifies that names are unique case-insensitively, as
// they must be before writing them into one directory: on macOS and Windows
// two chapters named `Foo.snbt` and `foo.snbt` merge into one file, and FTB
// Quests would rename one itself (PLAN.md §1.5). We error instead — explicit
// beats silent rename. The error names every collision in sorted order so the
// message is deterministic.
func CheckCaseCollisions(names []string) error {
	seen := make(map[string]string, len(names))
	var collisions [][2]string
	for _, n := range names {
		lower := strings.ToLower(n)
		prev, ok := seen[lower]
		if !ok {
			seen[lower] = n
			continue
		}
		a, b := prev, n
		if a > b {
			a, b = b, a
		}
		collisions = append(collisions, [2]string{a, b})
	}
	if len(collisions) == 0 {
		return nil
	}
	sort.Slice(collisions, func(i, j int) bool {
		return collisions[i][0] < collisions[j][0] ||
			(collisions[i][0] == collisions[j][0] && collisions[i][1] < collisions[j][1])
	})
	parts := make([]string, len(collisions))
	for i, c := range collisions {
		if c[0] == c[1] {
			parts[i] = fmt.Sprintf("%q is duplicated", c[0])
		} else {
			parts[i] = fmt.Sprintf("%q and %q differ only in case", c[0], c[1])
		}
	}
	return fmt.Errorf("case-insensitive filename collision: %s", strings.Join(parts, "; "))
}

// TempDir creates a scratch directory under the OS temp location via
// os.MkdirTemp (TMPDIR/%TEMP% differ per OS; nothing here hardcodes a path).
// Removing it is the caller's job: os.RemoveAll(dir).
func TempDir(pattern string) (string, error) {
	if pattern == "" {
		pattern = "ftb-questgen-*"
	}
	return os.MkdirTemp("", pattern)
}
