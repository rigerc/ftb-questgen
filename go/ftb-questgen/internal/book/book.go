// Package book loads and saves an FTB Quests book directory:
//
//	chapters/*.snbt         one chapter per file
//	chapter_groups.snbt     chapter group list
//	lang/<locale>.snbt      lang-style books (1.21): title/description keys
//	reward_tables/*.snbt    loot tables referenced by table_id
//	data.snbt               book-level settings (version, ...)
//
// The model is deliberately shallow (PLAN.md §5 sketch, followed loosely):
// every chapter, group, lang file and table keeps its full parsed SNBT
// document — including the file-level trivia around the root compound — and
// the typed accessors are read-only views over it. Anything the model does
// not understand stays in the document, in order and verbatim, so load →
// save of an untouched book is byte-identical (the M1 acceptance).
//
// Ids stay raw strings here. The typed form, `ids.ID` (parsing, the
// [2, 2^63) rule), lives in internal/ids; the `-`/`#` no-id forms are
// normalized to "" by the ID accessors below and the raw text is kept.
package book

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ftb-questgen/internal/fsutil"
	"ftb-questgen/internal/snbt"
)

// Style says where display text lives (PLAN.md §1.1): lang-style books move
// titles and descriptions into lang/<locale>.snbt; inline-style books keep
// them in the chapter. Detection is structural — the file version is 13 for
// both generations, so it cannot decide this.
type Style int

const (
	StyleInline Style = iota
	StyleLang
)

func (s Style) String() string {
	if s == StyleLang {
		return "lang"
	}
	return "inline"
}

// docFile is one loaded .snbt source file: the root compound plus the trivia
// that surrounds it (leading comment, trailing newline), without which a
// re-emit would not be byte-identical.
type docFile struct {
	lead  string
	doc   *snbt.Compound
	trail string
}

func (d docFile) bytes() []byte {
	return snbt.File{Lead: d.lead, Root: d.doc, Trail: d.trail}.Bytes()
}

func loadDocFile(path string) (docFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return docFile{}, err
	}
	f, err := snbt.Parse(data)
	if err != nil {
		return docFile{}, err
	}
	doc, ok := f.Root.(*snbt.Compound)
	if !ok {
		return docFile{}, fmt.Errorf("root value is not a compound")
	}
	return docFile{lead: f.Lead, doc: doc, trail: f.Trail}, nil
}

// Book is a loaded book directory.
type Book struct {
	Dir      string
	Chapters []Chapter  // ordered by filename (byte order)
	Groups   []Group    // entries of chapter_groups.snbt
	Lang     []LangFile // ordered by locale (byte order)
	Tables   []Table    // reward_tables/*.snbt, ordered by filename (byte order)

	groups *docFile // chapter_groups.snbt, nil when the book has none
	data   *docFile // data.snbt, nil when the book has none
}

// Load reads a book directory. It fails on unreadable files, SNBT parse
// errors and case-insensitive filename collisions among chapter (and lang)
// files — the game renames colliding chapter files, we refuse instead
// (PLAN.md §1.5).
func Load(dir string) (*Book, error) {
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("book: %w", err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("book: %s is not a directory", dir)
	}
	b := &Book{Dir: dir}

	chNames, err := listSNBT(filepath.Join(dir, "chapters"))
	if err != nil {
		return nil, fmt.Errorf("book: %w", err)
	}
	if err := fsutil.CheckCaseCollisions(chNames); err != nil {
		return nil, fmt.Errorf("book: %w", err)
	}
	sort.Strings(chNames)
	for _, name := range chNames {
		raw, err := loadDocFile(filepath.Join(dir, "chapters", name))
		if err != nil {
			return nil, fmt.Errorf("book: chapter %s: %w", name, err)
		}
		b.Chapters = append(b.Chapters, Chapter{Filename: name, raw: raw})
	}

	if hasFile(filepath.Join(dir, "chapter_groups.snbt")) {
		raw, err := loadDocFile(filepath.Join(dir, "chapter_groups.snbt"))
		if err != nil {
			return nil, fmt.Errorf("book: chapter_groups.snbt: %w", err)
		}
		b.groups = &raw
		b.Groups = groups(raw.doc)
	}

	langNames, err := listSNBT(filepath.Join(dir, "lang"))
	if err != nil {
		return nil, fmt.Errorf("book: %w", err)
	}
	if err := fsutil.CheckCaseCollisions(langNames); err != nil {
		return nil, fmt.Errorf("book: %w", err)
	}
	sort.Strings(langNames)
	for _, name := range langNames {
		raw, err := loadDocFile(filepath.Join(dir, "lang", name))
		if err != nil {
			return nil, fmt.Errorf("book: lang %s: %w", name, err)
		}
		locale := strings.TrimSuffix(name, filepath.Ext(name))
		b.Lang = append(b.Lang, LangFile{Locale: locale, raw: raw})
	}

	tableNames, err := listSNBT(filepath.Join(dir, "reward_tables"))
	if err != nil {
		return nil, fmt.Errorf("book: %w", err)
	}
	if err := fsutil.CheckCaseCollisions(tableNames); err != nil {
		return nil, fmt.Errorf("book: %w", err)
	}
	sort.Strings(tableNames)
	for _, name := range tableNames {
		raw, err := loadDocFile(filepath.Join(dir, "reward_tables", name))
		if err != nil {
			return nil, fmt.Errorf("book: reward table %s: %w", name, err)
		}
		b.Tables = append(b.Tables, Table{Filename: name, raw: raw})
	}

	if hasFile(filepath.Join(dir, "data.snbt")) {
		raw, err := loadDocFile(filepath.Join(dir, "data.snbt"))
		if err != nil {
			return nil, fmt.Errorf("book: data.snbt: %w", err)
		}
		b.data = &raw
	}

	return b, nil
}

// SaveTo writes the book into dir. Every file is written atomically
// (fsutil.WriteFileAtomic) and every name set is re-checked for
// case-insensitive collisions before anything is written. data.snbt is
// written only when it was loaded — merge (M5) never touches it, but save is
// a whole-book operation.
func (b *Book) SaveTo(dir string) error {
	chapterNames := make([]string, 0, len(b.Chapters))
	for _, c := range b.Chapters {
		chapterNames = append(chapterNames, c.Filename)
	}
	if err := fsutil.CheckCaseCollisions(chapterNames); err != nil {
		return fmt.Errorf("book: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "chapters"), 0o755); err != nil {
		return fmt.Errorf("book: %w", err)
	}
	for _, c := range b.Chapters {
		if err := writeFile(filepath.Join(dir, "chapters", c.Filename), c.raw); err != nil {
			return err
		}
	}

	if b.groups != nil {
		if err := writeFile(filepath.Join(dir, "chapter_groups.snbt"), *b.groups); err != nil {
			return err
		}
	}

	if len(b.Lang) > 0 {
		langNames := make([]string, 0, len(b.Lang))
		for _, lf := range b.Lang {
			langNames = append(langNames, lf.Locale+".snbt")
		}
		if err := fsutil.CheckCaseCollisions(langNames); err != nil {
			return fmt.Errorf("book: %w", err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "lang"), 0o755); err != nil {
			return fmt.Errorf("book: %w", err)
		}
		for _, lf := range b.Lang {
			if err := writeFile(filepath.Join(dir, "lang", lf.Locale+".snbt"), lf.raw); err != nil {
				return err
			}
		}
	}

	if len(b.Tables) > 0 {
		tableNames := make([]string, 0, len(b.Tables))
		for _, t := range b.Tables {
			tableNames = append(tableNames, t.Filename)
		}
		if err := fsutil.CheckCaseCollisions(tableNames); err != nil {
			return fmt.Errorf("book: %w", err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "reward_tables"), 0o755); err != nil {
			return fmt.Errorf("book: %w", err)
		}
		for _, t := range b.Tables {
			if err := writeFile(filepath.Join(dir, "reward_tables", t.Filename), t.raw); err != nil {
				return err
			}
		}
	}

	if b.data != nil {
		if err := writeFile(filepath.Join(dir, "data.snbt"), *b.data); err != nil {
			return err
		}
	}

	return nil
}

// Style detects where the book's display text lives, from the files
// themselves (PLAN.md §1.1): any chapter.*/chapter_group.*/quest.* key in a
// lang file means lang-style.
func (b *Book) Style() Style {
	for i := range b.Lang {
		for _, e := range b.Lang[i].Entries() {
			if strings.HasPrefix(e.Key, "chapter.") ||
				strings.HasPrefix(e.Key, "chapter_group.") ||
				strings.HasPrefix(e.Key, "quest.") {
				return StyleLang
			}
		}
	}
	return StyleInline
}

// DataDoc returns the parsed data.snbt document, or nil when the book has none.
func (b *Book) DataDoc() *snbt.Compound {
	if b.data == nil {
		return nil
	}
	return b.data.doc
}

// DataBytes re-emits data.snbt exactly as loaded (same contract as
// Chapter.Bytes), or nil when the book has none. internal/gates' R15 audit
// scans this text and computes line numbers from it.
func (b *Book) DataBytes() []byte {
	if b.data == nil {
		return nil
	}
	return b.data.bytes()
}

// GroupsDoc returns the parsed chapter_groups.snbt document, or nil when the
// book has none. It is the document b.Groups are views over, so a consumer
// that appends entries to it (merge, M5) extends the same list SaveTo
// writes — while a book without the file stays untouched.
func (b *Book) GroupsDoc() *snbt.Compound {
	if b.groups == nil {
		return nil
	}
	return b.groups.doc
}

// Version returns the book's file version from data.snbt (13 at both pinned
// FTB tags).
func (b *Book) Version() (int, bool) {
	if b.data == nil {
		return 0, false
	}
	v, ok := b.data.doc.Get("version")
	if !ok {
		return 0, false
	}
	s, ok := v.(*snbt.Scalar)
	if !ok {
		return 0, false
	}
	n, err := s.Int64()
	if err != nil {
		return 0, false
	}
	return int(n), true
}

func writeFile(path string, raw docFile) error {
	if err := fsutil.WriteFileAtomic(path, raw.bytes(), 0o644); err != nil {
		return fmt.Errorf("book: write %s: %w", path, err)
	}
	return nil
}

// listSNBT lists *.snbt filenames in dir, sorted by bytes. A missing
// directory is not an error (empty list); anything else is.
func listSNBT(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Ext(e.Name()), ".snbt") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

func hasFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// groups extracts chapter group entries from the chapter_groups document.
func groups(doc *snbt.Compound) []Group {
	v, ok := doc.Get("chapter_groups")
	if !ok {
		return nil
	}
	list, ok := v.(*snbt.List)
	if !ok {
		return nil
	}
	var out []Group
	for i := range list.Items {
		if item, ok := list.Items[i].Value.(*snbt.Compound); ok {
			out = append(out, Group{doc: item})
		}
	}
	return out
}
