package style

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ftb-questgen/internal/snbt"
)

// TestDetectStructural pins the §1.1 detection rule against the committed
// fixture books — the version number is 13 in both, so only the files can
// decide.
func TestDetectStructural(t *testing.T) {
	cases := []struct {
		rel  string
		want Kind
	}{
		// lang/en_us.snbt with chapter.*/quest.*/chapter_group.* keys
		{"../../testdata/books/host-crlf", StyleLang},
		{"../../testdata/books/donor", StyleLang},
		{"../../testdata/books/merged", StyleLang},
		// no lang dir at all
		{"../../testdata/books/inline", StyleInline},
		{"../../testdata/books/qbedit-grid", StyleInline},
	}
	for _, c := range cases {
		got, err := Detect(c.rel)
		if err != nil {
			t.Fatalf("Detect(%s): %v", c.rel, err)
		}
		if got != c.want {
			t.Errorf("Detect(%s) = %s, want %s", c.rel, got, c.want)
		}
	}
}

func TestDetectMissingLangDir(t *testing.T) {
	dir := t.TempDir()
	got, err := Detect(dir)
	if err != nil || got != StyleInline {
		t.Errorf("Detect(empty dir) = %s, %v; want inline", got, err)
	}
	// A lang dir with no quest-shaped keys is still inline.
	if err := os.MkdirAll(filepath.Join(dir, "lang"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lang", "en_us.snbt"),
		[]byte("{ some.other.key: \"x\" }"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = Detect(dir)
	if err != nil || got != StyleInline {
		t.Errorf("Detect(lang without quest keys) = %s, %v; want inline", got, err)
	}
}

// TestInlineEncoder pins the inline shapes (§1.8): quest title/subtitle are
// plain strings, chapter subtitle is a list, description is a list.
func TestInlineEncoder(t *testing.T) {
	enc := NewEncoder(StyleInline)
	if enc.Style() != StyleInline {
		t.Fatal("wrong style")
	}

	quest := &snbt.Compound{}
	setID(quest, "2B2B2B2B2B2B2B2B")
	enc.Quest(quest, QuestText{Title: "First steps", Subtitle: "Go on", Desc: []string{"&7Do the thing"}})
	if got := scalarText(quest, "title"); got != "First steps" {
		t.Errorf("quest title = %q", got)
	}
	if got := scalarText(quest, "subtitle"); got != "Go on" {
		t.Errorf("quest subtitle = %q (plain string, not a list)", got)
	}
	if lines := listText(quest, "description"); len(lines) != 1 || lines[0] != "&7Do the thing" {
		t.Errorf("quest description = %v", lines)
	}
	if enc.LangEntries() != nil {
		t.Errorf("inline encoder must not collect lang entries")
	}
}

// TestLangEncoder pins the closed key set (PLAN.md §1.3): exactly
// title / quest_subtitle / quest_desc / chapter_subtitle, strings vs lists,
// and NO task.<id>.title key anywhere.
func TestLangEncoder(t *testing.T) {
	enc := NewEncoder(StyleLang)
	if enc.Style() != StyleLang {
		t.Fatal("wrong style")
	}

	chapter := &snbt.Compound{}
	setID(chapter, "1B1B1B1B1B1B1B1B")
	enc.Chapter(chapter, Text{
		Title:    "Welcome",
		Subtitle: []string{"&7fixture"},
	})
	if scalarText(chapter, "title") != "" {
		t.Errorf("lang-style chapters must stay clean of inline text")
	}

	quest := &snbt.Compound{}
	setID(quest, "1C1C1C1C1C1C1C1C")
	enc.Quest(quest, QuestText{Title: "Start", Subtitle: "Go", Desc: []string{"line"}})

	group := &snbt.Compound{}
	setID(group, "1A1A1A1A1A1A1A1A")
	enc.Group(group, "GETTING STARTED")

	entries := enc.LangEntries()
	var keys []string
	for _, e := range entries {
		keys = append(keys, e.Key)
	}
	want := []string{
		"chapter.1B1B1B1B1B1B1B1B.chapter_subtitle",
		"chapter.1B1B1B1B1B1B1B1B.title",
		"chapter_group.1A1A1A1A1A1A1A1A.title",
		"quest.1C1C1C1C1C1C1C1C.quest_desc",
		"quest.1C1C1C1C1C1C1C1C.quest_subtitle",
		"quest.1C1C1C1C1C1C1C1C.title",
	}
	if strings.Join(keys, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lang keys = %v, want %v (sorted, closed set)", keys, want)
	}
	// value shapes: titles strings, quest_desc/chapter_subtitle lists
	for _, e := range entries {
		switch {
		case strings.HasSuffix(e.Key, ".title") || strings.HasSuffix(e.Key, ".quest_subtitle"):
			if _, ok := e.Value.(*snbt.Scalar); !ok {
				t.Errorf("%s must be a string", e.Key)
			}
		case strings.HasSuffix(e.Key, ".quest_desc") || strings.HasSuffix(e.Key, ".chapter_subtitle"):
			if _, ok := e.Value.(*snbt.List); !ok {
				t.Errorf("%s must be a list", e.Key)
			}
		}
		if strings.Contains(e.Key, ".task.") {
			t.Errorf("task.<id>.title keys are gone from the format (PLAN §1.3): %s", e.Key)
		}
	}
}

// TestDetectParsesRealLangFile guards Detect against a fixture lang file
// with real trivia (comments, CRLF).
func TestDetectParsesRealLangFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "lang"), 0o755); err != nil {
		t.Fatal(err)
	}
	data := "# a comment\r\n{\r\n\tchapter.1B1B1B1B1B1B1B1B.title: \"Welcome\"\r\n}\r\n"
	if err := os.WriteFile(filepath.Join(dir, "lang", "en_us.snbt"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Detect(dir)
	if err != nil || got != StyleLang {
		t.Errorf("Detect = %s, %v; want lang", got, err)
	}
}

// --- tiny helpers over the snbt document model -------------------------

func setID(doc *snbt.Compound, id string) {
	sc := snbt.NewString(id)
	doc.Fields = append(doc.Fields, snbt.Field{Key: "id", KeyRaw: "id", Infix: " ", Value: &sc})
}

func scalarText(doc *snbt.Compound, key string) string {
	v, ok := doc.Get(key)
	if !ok {
		return ""
	}
	s, ok := v.(*snbt.Scalar)
	if !ok {
		return ""
	}
	return s.Text()
}

func listText(doc *snbt.Compound, key string) []string {
	v, ok := doc.Get(key)
	if !ok {
		return nil
	}
	list, ok := v.(*snbt.List)
	if !ok {
		return nil
	}
	var out []string
	for _, it := range list.Items {
		if s, ok := it.Value.(*snbt.Scalar); ok {
			out = append(out, s.Text())
		}
	}
	return out
}
