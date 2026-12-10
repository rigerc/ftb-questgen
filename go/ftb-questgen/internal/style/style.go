// Package style handles the one format difference between the two pinned
// FTB Quests generations: where display text lives (PLAN.md §1.1, §6.3).
//
// The file version does NOT decide this — BaseQuestFile.VERSION is 13 at
// both pinned tags. Detection is structural: any `chapter.*`,
// `chapter_group.*` or `quest.*` key in a `lang/*.snbt` file means
// lang-style (1.21.1); anything else means inline-style (1.20.1). A
// `--format auto` that only looked at the version number would pick wrong.
//
// The model is style-neutral (§6.11 "style adapters, not forks"): the text
// of a chapter (its own title/subtitle, its group's title, and each quest's
// title/subtitle/description) is one style-neutral Text payload, and an
// Encoder places it — either into the chapter/quest/group documents
// themselves (inline) or into the `lang/<locale>.snbt` key list (lang). A
// later format is a new Encoder, not a fork of the model.
//
// The lang key set is CLOSED (PLAN.md §1.3, FTB's TranslationKey): title,
// quest_subtitle, quest_desc, chapter_subtitle. Titles are strings;
// quest_desc and chapter_subtitle are lists. There is NO `task.<id>.title`
// key — task titles are inline fields (the reference's `task.` example
// predates the format's current shape).
package style

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ftb-questgen/internal/snbt"
)

// Kind says where display text lives.
type Kind int

const (
	// StyleInline keeps titles and descriptions in the chapter files
	// (1.20.1 generation).
	StyleInline Kind = iota
	// StyleLang moves them into lang/<locale>.snbt (1.21.1 generation).
	StyleLang
)

func (k Kind) String() string {
	switch k {
	case StyleLang:
		return "lang"
	default:
		return "inline"
	}
}

// Detect inspects a book directory's lang files and reports where its text
// lives. The rule is structural (PLAN.md §1.1): a lang file carrying any
// chapter./chapter_group./quest. key means lang-style; a missing lang dir
// (or one with no such keys) means inline-style.
//
// This mirrors book.Book.Style() for directories — the standalone form the
// CLI's --format auto uses, so it can decide without loading a whole book.
func Detect(dir string) (Kind, error) {
	names, err := listLang(dir)
	if err != nil {
		return StyleInline, err
	}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, "lang", name))
		if err != nil {
			return StyleInline, fmt.Errorf("style: read lang/%s: %w", name, err)
		}
		f, err := snbt.Parse(data)
		if err != nil {
			return StyleInline, fmt.Errorf("style: parse lang/%s: %w", name, err)
		}
		doc, ok := f.Root.(*snbt.Compound)
		if !ok {
			continue
		}
		for i := range doc.Fields {
			key := doc.Fields[i].Key
			if strings.HasPrefix(key, "chapter.") ||
				strings.HasPrefix(key, "chapter_group.") ||
				strings.HasPrefix(key, "quest.") {
				return StyleLang, nil
			}
		}
	}
	return StyleInline, nil
}

// listLang lists lang/*.snbt names sorted by bytes; a missing lang dir is
// an empty list (book.listSNBT's rule).
func listLang(dir string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(dir, "lang"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("style: %w", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".snbt") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// -----------------------------------------------------------------------
// The style-neutral text payload and the per-style encoders.

// Text is one chapter's display text, style-neutral: where it ends up is
// the Encoder's decision, not the model's.
type Text struct {
	Title      string   // chapter title
	Subtitle   []string // chapter subtitle lines
	GroupTitle string   // the chapter group's display title
	Quests     []QuestText
}

// QuestText is one quest's display text, in Text.Quests order.
type QuestText struct {
	Title    string
	Subtitle string
	Desc     []string
}

// Encoder places a chapter's text for one style.
//
// Call order (build's): for each chapter, Chapter(chapterDoc, text) — then
// per quest, Quest(questDoc, questText) in Text.Quests order — then Group
// for the chapter's group document (after its id is set), then LangEntries
// once at the end. Lang-style encoders read the object ids back out of the
// documents to form the keys, so the caller never re-states them.
type Encoder interface {
	// Style reports which style this encoder writes.
	Style() Kind
	// Chapter adds the chapter-level inline text (inline style) or
	// collects lang keys (lang style). doc carries the chapter's id field.
	Chapter(doc *snbt.Compound, t Text)
	// Quest adds one quest's text; doc carries the quest's id field.
	Quest(doc *snbt.Compound, t QuestText)
	// Group adds the group's text; doc carries the group's id field.
	Group(doc *snbt.Compound, title string)
	// LangEntries returns the collected lang entries, key-sorted
	// (deterministic; non-empty for lang style only).
	LangEntries() []Entry
}

// Entry is one lang key with its value, ready for the lang document.
type Entry struct {
	Key   string
	Value snbt.Value
}

// NewEncoder returns the encoder for a style.
func NewEncoder(kind Kind) Encoder {
	switch kind {
	case StyleLang:
		return &langEncoder{}
	default:
		return &inlineEncoder{}
	}
}

// -----------------------------------------------------------------------
// Inline (1.20.1): text stays in the documents.
//
// Shapes follow PLAN.md §1.8 (the pinned facts): quest title and subtitle
// are plain strings, chapter subtitle is a list, description may be a
// string or a list and is written back as a list.

type inlineEncoder struct{}

func (*inlineEncoder) Style() Kind { return StyleInline }

func (*inlineEncoder) Chapter(doc *snbt.Compound, t Text) {
	if t.Title != "" {
		setField(doc, "title", strScalar(t.Title))
	}
	if len(t.Subtitle) > 0 {
		setField(doc, "subtitle", stringList(t.Subtitle))
	}
}

func (*inlineEncoder) Quest(doc *snbt.Compound, t QuestText) {
	if t.Title != "" {
		setField(doc, "title", strScalar(t.Title))
	}
	if t.Subtitle != "" {
		setField(doc, "subtitle", strScalar(t.Subtitle))
	}
	if len(t.Desc) > 0 {
		setField(doc, "description", stringList(t.Desc))
	}
}

func (*inlineEncoder) Group(doc *snbt.Compound, title string) {
	if title != "" {
		setField(doc, "title", strScalar(title))
	}
}

func (*inlineEncoder) LangEntries() []Entry { return nil }

// -----------------------------------------------------------------------
// Lang (1.21.1): text moves to lang/<locale>.snbt under the closed key set.

type langEncoder struct {
	entries []Entry
}

func (*langEncoder) Style() Kind { return StyleLang }

func (e *langEncoder) Chapter(doc *snbt.Compound, t Text) {
	id := objectID(doc)
	if id == "" {
		return
	}
	if t.Title != "" {
		e.add("chapter."+id+".title", strScalar(t.Title))
	}
	if len(t.Subtitle) > 0 {
		e.add("chapter."+id+".chapter_subtitle", stringList(t.Subtitle))
	}
}

func (e *langEncoder) Quest(doc *snbt.Compound, t QuestText) {
	id := objectID(doc)
	if id == "" {
		return
	}
	if t.Title != "" {
		e.add("quest."+id+".title", strScalar(t.Title))
	}
	if t.Subtitle != "" {
		e.add("quest."+id+".quest_subtitle", strScalar(t.Subtitle))
	}
	if len(t.Desc) > 0 {
		e.add("quest."+id+".quest_desc", stringList(t.Desc))
	}
}

func (e *langEncoder) Group(doc *snbt.Compound, title string) {
	id := objectID(doc)
	if id == "" || title == "" {
		return
	}
	e.add("chapter_group."+id+".title", strScalar(title))
}

// LangEntries returns the entries sorted by key (byte order) so the lang
// document is deterministic regardless of the placement call order.
func (e *langEncoder) LangEntries() []Entry {
	out := append([]Entry(nil), e.entries...)
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func (e *langEncoder) add(key string, v snbt.Value) {
	e.entries = append(e.entries, Entry{Key: key, Value: v})
}

// objectID reads an object's id field (normalized: "-" / "#…" → "").
func objectID(doc *snbt.Compound) string {
	v, ok := doc.Get("id")
	if !ok {
		return ""
	}
	s, ok := v.(*snbt.Scalar)
	if !ok {
		return ""
	}
	text := s.Text()
	if text == "-" || strings.HasPrefix(text, "#") {
		return ""
	}
	return text
}

// -----------------------------------------------------------------------
// small builders shared by both encoders

func strScalar(s string) snbt.Value {
	sc := snbt.NewString(s)
	return &sc
}

func stringList(lines []string) snbt.Value {
	list := &snbt.List{}
	for _, line := range lines {
		sc := snbt.NewString(line)
		list.Items = append(list.Items, snbt.Item{Value: &sc})
	}
	return list
}

// setField adds or replaces a top-level field. The canonical dump sorts
// fields anyway, so insertion order is irrelevant; replacement keeps the
// field count sane when an encoder runs twice.
func setField(doc *snbt.Compound, key string, v snbt.Value) {
	for i := range doc.Fields {
		if doc.Fields[i].Key == key {
			doc.Fields[i].Value = v
			doc.Fields[i].KeyRaw = key
			return
		}
	}
	doc.Fields = append(doc.Fields, snbt.Field{Key: key, KeyRaw: key, Infix: " ", Value: v})
}
