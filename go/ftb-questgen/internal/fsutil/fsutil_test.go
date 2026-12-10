package fsutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFileAtomicCreateAndReplace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "book.snbt")

	if err := WriteFileAtomic(path, []byte("first\r\n"), 0o644); err != nil {
		t.Fatalf("write new: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "first\r\n" {
		t.Fatalf("read back = %q, %v", got, err)
	}

	// Replace with different length content; must not append or leave temp files.
	if err := WriteFileAtomic(path, []byte("second\nlonger"), 0o644); err != nil {
		t.Fatalf("write replace: %v", err)
	}
	got, err = os.ReadFile(path)
	if err != nil || string(got) != "second\nlonger" {
		t.Fatalf("read back after replace = %q, %v", got, err)
	}

	matches, err := filepath.Glob(filepath.Join(dir, "*.tmp-*"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("temp files left behind: %v", matches)
	}
}

func TestWriteFileAtomicMissingDir(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "no", "such", "dir", "f.snbt")
	if err := WriteFileAtomic(missing, []byte("x"), 0o644); err == nil {
		t.Fatal("want error for missing directory")
	}
	// No temp files should linger in any nearby directory.
	matches, _ := filepath.Glob(filepath.Join(dir, "**", "*.tmp-*"))
	if len(matches) != 0 {
		t.Fatalf("temp files left behind: %v", matches)
	}
}

func TestDetectNewline(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want Newline
	}{
		{"crlf", "{\r\n\ta: 1\r\n}\r\n", NewlineCRLF},
		{"lf", "{\n\ta: 1\n}\n", NewlineLF},
		{"none", "{ a: 1 }", ""},
		{"crlf majority", "{\r\n\ta: 1\n}\r\n", NewlineCRLF},
		{"lf majority", "{\n\ta: 1\r\n}\n", NewlineLF},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectNewline([]byte(tc.in)); got != tc.want {
				t.Fatalf("DetectNewline = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCheckCaseCollisions(t *testing.T) {
	if err := CheckCaseCollisions([]string{"a.snbt", "b.snbt", "C.snbt"}); err != nil {
		t.Fatalf("unique names flagged: %v", err)
	}
	err := CheckCaseCollisions([]string{"Caps.snbt", "caps.snbt"})
	if err == nil {
		t.Fatal("case collision not detected")
	}
	if !strings.Contains(err.Error(), "Caps.snbt") || !strings.Contains(err.Error(), "caps.snbt") {
		t.Fatalf("error does not name both files: %v", err)
	}
	// Deterministic message: same input, same bytes, and sorted naming.
	err2 := CheckCaseCollisions([]string{"caps.snbt", "Caps.snbt"})
	if err.Error() != err2.Error() {
		t.Fatalf("error message not deterministic:\n %s\n %s", err, err2)
	}
}

func TestTempDir(t *testing.T) {
	dir, err := TempDir("")
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}
	defer os.RemoveAll(dir)
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		t.Fatalf("TempDir result not a dir: %v", err)
	}
	if !strings.Contains(filepath.Base(dir), "ftb-questgen-") {
		t.Fatalf("TempDir prefix missing: %s", dir)
	}
}
