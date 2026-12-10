package book

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func fixture(t *testing.T, rel string) string {
	t.Helper()
	return filepath.Join("..", "..", "testdata", rel)
}

func load(t *testing.T, rel string) *Book {
	t.Helper()
	b, err := Load(fixture(t, rel))
	if err != nil {
		t.Fatalf("Load(%s): %v", rel, err)
	}
	return b
}

// saveToTemp saves b into a fresh temp dir and returns the dir.
func saveToTemp(t *testing.T, b *Book) string {
	t.Helper()
	dir := t.TempDir()
	if err := b.SaveTo(dir); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	return dir
}

func tree(t *testing.T, root string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = data
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return out
}

func compareTrees(t *testing.T, wantDir, gotDir string) {
	t.Helper()
	want := tree(t, wantDir)
	got := tree(t, gotDir)
	var wantKeys, gotKeys []string
	for k := range want {
		wantKeys = append(wantKeys, k)
	}
	for k := range got {
		gotKeys = append(gotKeys, k)
	}
	sort.Strings(wantKeys)
	sort.Strings(gotKeys)
	if strings.Join(wantKeys, ",") != strings.Join(gotKeys, ",") {
		t.Fatalf("file sets differ:\n want: %v\n got:  %v", wantKeys, gotKeys)
	}
	for _, k := range wantKeys {
		if !bytes.Equal(want[k], got[k]) {
			t.Fatalf("file %s differs\n want %q\n got  %q", k, want[k], got[k])
		}
	}
}

// TestLoadSaveRoundTrip is the M1 book-level acceptance: load a book from disk
// and save it unchanged, and every file must come back byte-identical.
func TestLoadSaveRoundTrip(t *testing.T) {
	for _, rel := range []string{"books/host-crlf", "books/donor", "books/merged", "books/inline"} {
		t.Run(rel, func(t *testing.T) {
			b := load(t, rel)
			saved := saveToTemp(t, b)
			compareTrees(t, fixture(t, rel), saved)
		})
	}
}

func TestChapterAccess(t *testing.T) {
	b := load(t, "books/host-crlf")
	if len(b.Chapters) != 1 {
		t.Fatalf("chapters = %d, want 1", len(b.Chapters))
	}
	c := b.Chapters[0]
	if c.Filename != "welcome.snbt" {
		t.Errorf("filename = %q", c.Filename)
	}
	if got := c.ID(); got != "1B1B1B1B1B1B1B1B" {
		t.Errorf("ID = %q", got)
	}
	if got := c.Group(); got != "1A1A1A1A1A1A1A1A" {
		t.Errorf("Group = %q", got)
	}
	if got := c.Title(); got != "" {
		t.Errorf("Title = %q, want empty (title lives in lang)", got)
	}
	qs := c.Quests()
	if len(qs) != 1 || qs[0].ID() != "1C1C1C1C1C1C1C1C" {
		t.Fatalf("quests = %v", qs)
	}
	if got := len(qs[0].Tasks()); got != 1 {
		t.Errorf("tasks = %d, want 1", got)
	}
	if got := qs[0].Tasks()[0].Type(); got != "checkmark" {
		t.Errorf("task type = %q", got)
	}
}

func TestInlineBookAccess(t *testing.T) {
	b := load(t, "books/inline")
	if len(b.Chapters) != 1 {
		t.Fatalf("chapters = %d", len(b.Chapters))
	}
	c := b.Chapters[0]
	if got := c.Title(); got != "Basics" {
		t.Errorf("Title = %q, want Basics (inline style keeps title in chapter)", got)
	}
	qs := c.Quests()
	if len(qs) != 2 {
		t.Fatalf("quests = %d, want 2", len(qs))
	}
	if got := qs[1].Title(); got != "Second" {
		t.Errorf("quest[1].Title = %q", got)
	}
	if deps := qs[1].Dependencies(); len(deps) != 1 || deps[0] != "2B2B2B2B2B2B2B2B" {
		t.Fatalf("deps = %v", deps)
	}
}

func TestNoIDForms(t *testing.T) {
	// Build a book dir with - and #-prefixed ids; they load without error and
	// normalize to "no id" (empty string), while the raw value is preserved in
	// the document.
	dir := t.TempDir()
	chapters := filepath.Join(dir, "chapters")
	if err := os.Mkdir(chapters, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	doc := "{\n\tid: \"-\"\n\tgroup: \"#7F\"\n\tfilename: \"weird\"\n\tquests: [ { id: \"#\" } ]\n}\n"
	if err := os.WriteFile(filepath.Join(chapters, "weird.snbt"), []byte(doc), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	b, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c := b.Chapters[0]
	if got := c.ID(); got != "" {
		t.Errorf("chapter ID with \"-\" = %q, want \"\"", got)
	}
	if got := c.RawID(); got != "-" {
		t.Errorf("RawID = %q, want \"-\"", got)
	}
	if got := c.Group(); got != "#7F" {
		t.Errorf("Group = %q (group is not an id field; raw text expected)", got)
	}
	if got := c.Quests()[0].ID(); got != "" {
		t.Errorf("quest ID with \"#\" = %q, want \"\"", got)
	}
}

func TestLangEntries(t *testing.T) {
	b := load(t, "books/host-crlf")
	if len(b.Lang) != 1 || b.Lang[0].Locale != "en_us" {
		t.Fatalf("lang = %+v", b.Lang)
	}
	entries := b.Lang[0].Entries()
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	var questTitle string
	for _, e := range entries {
		if e.Key == "quest.1C1C1C1C1C1C1C1C.title" {
			questTitle = e.Text
		}
	}
	if questTitle != "Start" {
		t.Fatalf("quest title entry = %q", questTitle)
	}
}

func TestStyleDetection(t *testing.T) {
	cases := []struct {
		rel  string
		want Style
	}{
		{"books/host-crlf", StyleLang},
		{"books/merged", StyleLang},
		{"books/inline", StyleInline},
		{"books/donor", StyleLang},
	}
	for _, tc := range cases {
		if got := load(t, tc.rel).Style(); got != tc.want {
			t.Errorf("%s: style = %v, want %v", tc.rel, got, tc.want)
		}
	}
}

func TestDataVersion(t *testing.T) {
	b := load(t, "books/host-crlf")
	if v, ok := b.Version(); !ok || v != 13 {
		t.Fatalf("Version = %d, %v; want 13", v, ok)
	}
	if _, ok := load(t, "books/inline").Version(); ok {
		t.Error("Version should be absent without data.snbt")
	}
}

func TestGroups(t *testing.T) {
	b := load(t, "books/donor")
	if len(b.Groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(b.Groups))
	}
	if got := b.Groups[0].ID(); got != "1111111111111111" {
		t.Errorf("group ID = %q", got)
	}
}

func TestRewardTables(t *testing.T) {
	b := load(t, "books/donor")
	if len(b.Tables) != 1 {
		t.Fatalf("tables = %d, want 1", len(b.Tables))
	}
	if b.Tables[0].Filename != "common_crate.snbt" {
		t.Errorf("table filename = %q", b.Tables[0].Filename)
	}
}

func TestCaseCollisionIsHardError(t *testing.T) {
	_, err := Load(fixture(t, "books/case-collision"))
	if err == nil {
		t.Fatal("case-collision book must fail to load")
	}
	if !strings.Contains(err.Error(), "case") {
		t.Fatalf("error should mention case collision: %v", err)
	}
}

// TestRewardTablesCaseCollisionIsHardError covers the same rule for
// reward_tables/ (PLAN.md §6.13: same rule as chapters). The collision is
// built in a temp dir because committed case-colliding filenames cannot be
// checked out on case-insensitive filesystems (macOS/Windows).
func TestRewardTablesCaseCollisionIsHardError(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{"chapters"} {
		if err := os.MkdirAll(filepath.Join(dir, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	chapter := "{\n\tfilename: \"welcome\"\n\tid: \"1B1B1B1B1B1B1B1B\"\n\torder_index: 0\n\tquests: []\n}\n"
	table := "{\n\tid: \"2297E2492DE046DA\"\n\tloot_size: 1\n\trewards: []\n}\n"
	tablesDir := filepath.Join(dir, "reward_tables")
	if err := os.MkdirAll(tablesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "chapters", "welcome.snbt"), []byte(chapter), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Caps.snbt", "caps.snbt"} {
		if err := os.WriteFile(filepath.Join(tablesDir, name), []byte(table), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, err := Load(dir)
	if err == nil {
		t.Fatal("case-colliding reward_tables filenames must fail to load")
	}
	if !strings.Contains(err.Error(), "case") {
		t.Fatalf("error should mention case collision: %v", err)
	}
}

func TestChaptersSortedByFilename(t *testing.T) {
	// merged has chapters welcome.snbt and fixture_mod_progression.snbt; the
	// loaded order must be byte-order sorted: fixture... < welcome...
	b := load(t, "books/merged")
	if len(b.Chapters) != 2 {
		t.Fatalf("chapters = %d", len(b.Chapters))
	}
	if b.Chapters[0].Filename != "fixture_mod_progression.snbt" {
		t.Errorf("first chapter = %q", b.Chapters[0].Filename)
	}
	if b.Chapters[1].Filename != "welcome.snbt" {
		t.Errorf("second chapter = %q", b.Chapters[1].Filename)
	}
}
