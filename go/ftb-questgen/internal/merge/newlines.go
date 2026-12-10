package merge

// Line endings are data (§6.4): per file, not per line. The merge's two
// regimes:
//
//   - a TOUCHED file (chapter_groups.snbt, a lang file) keeps its own
//     dominant ending — fsutil.DetectNewline over the file's current bytes;
//   - a NEW file (a merged chapter, a lang file the target lacked) takes
//     the book's majority ending, the Python oracle's book_newline policy —
//     so a CRLF book stays CRLF, and the game's next save never finds a mix.
//
// Touched files converge to the canonical writer's alphabetical-key output
// (§6.2) — Dump emits LF, so the ending is applied as an explicit byte
// replacement over structural separators. SNBT escapes newlines inside
// strings, so no content newline can be corrupted by this.

import (
	"bytes"
	"os"
	"path/filepath"

	"ftb-questgen/internal/fsutil"
	"ftb-questgen/internal/snbt"
)

// writeCanonical dumps one document through the canonical writer and writes
// it atomically with the given line ending.
func writeCanonical(path string, doc *snbt.Compound, nl fsutil.Newline) error {
	data := snbt.Dump(doc)
	if nl == fsutil.NewlineCRLF {
		data = bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))
	}
	if err := fsutil.WriteFileAtomic(path, data, 0o644); err != nil {
		return err
	}
	return nil
}

// fileNewline reads a file's dominant ending straight from disk; an
// unreadable or ending-less file yields LF.
func fileNewline(path string) fsutil.Newline {
	data, err := os.ReadFile(path)
	if err != nil {
		return fsutil.NewlineLF
	}
	if nl := fsutil.DetectNewline(data); nl != "" {
		return nl
	}
	return fsutil.NewlineLF
}

// bookNewline is the oracle's book_newline: the line ending most of the
// book's chapters, lang files and chapter_groups.snbt already use. A mixed
// book converges on the majority instead of widening the mix; a book with
// no line breaks at all yields LF.
func bookNewline(bookDir string) fsutil.Newline {
	crlf, lf := 0, 0
	vote := func(data []byte) {
		hasCRLF := bytes.Contains(data, []byte("\r\n"))
		hasLF := bytes.Contains(data, []byte("\n"))
		if hasCRLF {
			crlf++
		} else if hasLF {
			lf++
		}
	}
	read := func(path string) {
		if data, err := os.ReadFile(path); err == nil {
			vote(data)
		}
	}
	chapters := filepath.Join(bookDir, "chapters")
	if entries, err := os.ReadDir(chapters); err == nil {
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != ".snbt" {
				continue
			}
			read(filepath.Join(chapters, e.Name()))
		}
	}
	lang := filepath.Join(bookDir, "lang")
	if entries, err := os.ReadDir(lang); err == nil {
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != ".snbt" {
				continue
			}
			read(filepath.Join(lang, e.Name()))
		}
	}
	read(filepath.Join(bookDir, "chapter_groups.snbt"))
	if crlf >= lf && crlf > 0 {
		return fsutil.NewlineCRLF
	}
	return fsutil.NewlineLF
}
