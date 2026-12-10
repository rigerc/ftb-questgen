package merge

// Test helpers shared by the merge tests.

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/ids"
	"ftb-questgen/internal/snbt"
)

// restampHex is the seeded path the merge uses, exposed for expectations.
func restampHex(old, seed string) string {
	return ids.Restamp(old, seed, "").Hex()
}

// copyTree copies a fixture tree to dir (raw bytes).
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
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

// writeRuntime writes a bridge runtime.json with the given port, mtime now.
func writeRuntime(t *testing.T, path string, port int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, fmt.Appendf(nil, `{"port": %d, "token": "t"}`, port), 0o644); err != nil {
		t.Fatal(err)
	}
}

// staleRuntime back-dates runtime.json so the freshness window does not
// consider it live.
func staleRuntime(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// mustDoc parses one fixture chapter (for id-path unit tests).
func mustDoc(t *testing.T, bookDir, stem string) *snbt.Compound {
	t.Helper()
	b, err := book.Load(bookDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range b.Chapters {
		if c.Filename == stem+".snbt" {
			return c.Doc()
		}
	}
	t.Fatalf("no chapter %s in %s", stem, bookDir)
	return nil
}

func mustDonor(t *testing.T, dir string) *book.Book {
	t.Helper()
	b, err := book.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// assertSameTree compares two directory trees byte for byte (same file set,
// same bytes) — the determinism/golden assertion.
func assertSameTree(t *testing.T, a, b string) {
	t.Helper()
	entriesA, err := walkTree(a)
	if err != nil {
		t.Fatal(err)
	}
	entriesB, err := walkTree(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(entriesA) != len(entriesB) {
		t.Fatalf("file counts differ: %d vs %d", len(entriesA), len(entriesB))
	}
	for rel, dataA := range entriesA {
		dataB, ok := entriesB[rel]
		if !ok {
			t.Fatalf("file %s missing in second tree", rel)
		}
		if string(dataA) != string(dataB) {
			t.Fatalf("file %s differs between trees (must be byte-identical)", rel)
		}
	}
}

func walkTree(dir string) (map[string][]byte, error) {
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = data
		return nil
	})
	return out, err
}
