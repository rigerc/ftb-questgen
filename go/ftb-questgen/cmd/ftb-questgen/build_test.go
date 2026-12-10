package main

import (
	"os"
	"path/filepath"
	"testing"

	"ftb-questgen/internal/style"
)

// TestResolveFormat pins --format: explicit generations map directly; auto
// follows the out target — an existing book is detected structurally (§1.1),
// anything else is lang-style.
func TestResolveFormat(t *testing.T) {
	// explicit flags
	if k, err := resolveFormat("1.21", ""); err != nil || k != style.StyleLang {
		t.Errorf("1.21 = %s, %v", k, err)
	}
	if k, err := resolveFormat("1.20", ""); err != nil || k != style.StyleInline {
		t.Errorf("1.20 = %s, %v", k, err)
	}
	if _, err := resolveFormat("2.19", ""); err == nil {
		t.Error("unknown format must error")
	}

	// auto against an existing lang-style book (the committed fixture)
	if k, err := resolveFormat("auto", "../../testdata/books/host-crlf"); err != nil || k != style.StyleLang {
		t.Errorf("auto(lang book) = %s, %v", k, err)
	}
	if k, err := resolveFormat("auto", "../../testdata/books/inline"); err != nil || k != style.StyleInline {
		t.Errorf("auto(inline book) = %s, %v", k, err)
	}

	// auto against an empty dir (no book yet) → lang-style, the format new
	// donor books ship in
	dir := t.TempDir()
	if k, err := resolveFormat("auto", dir); err != nil || k != style.StyleLang {
		t.Errorf("auto(empty dir) = %s, %v", k, err)
	}

	// auto against a directory that exists but is not a book
	notBook := t.TempDir()
	if err := os.WriteFile(filepath.Join(notBook, "stray.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if k, err := resolveFormat("auto", notBook); err != nil || k != style.StyleLang {
		t.Errorf("auto(non-book dir) = %s, %v", k, err)
	}
}
