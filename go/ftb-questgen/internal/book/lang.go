package book

import (
	"strings"

	"ftb-questgen/internal/snbt"
)

// LangFile is one lang/<locale>.snbt file. Its keys look like
// `chapter.<id>.title`, `quest.<id>.quest_subtitle`, `quest.<id>.quest_desc`.
// The key set is closed (PLAN.md §1.3): title, quest_subtitle, quest_desc,
// chapter_subtitle — titles are strings, quest_desc/chapter_subtitle are
// lists.
type LangFile struct {
	Locale string // e.g. "en_us"

	raw docFile
}

// Doc returns the lang file's full parsed document.
func (lf LangFile) Doc() *snbt.Compound { return lf.raw.doc }

// Bytes re-emits the lang file exactly as loaded (byte-identical to the
// source, like Chapter.Bytes) — the lexical audits in internal/gates scan it.
func (lf LangFile) Bytes() []byte { return lf.raw.bytes() }

// Entry is one lang key with its value. Text is the decoded string for
// string values, the lines joined with "\n" for list values (as the game
// renders them), and "" for anything else.
type Entry struct {
	Key   string
	Text  string
	Value snbt.Value
}

// Entries returns the lang entries in document order. Lang keys are dotted
// identifiers read verbatim by the SNBT parser; their order matters because
// it is what a byte-identical round-trip preserves.
func (lf LangFile) Entries() []Entry {
	var out []Entry
	for i := range lf.raw.doc.Fields {
		f := &lf.raw.doc.Fields[i]
		e := Entry{Key: f.Key, Value: f.Value}
		switch v := f.Value.(type) {
		case *snbt.Scalar:
			e.Text = v.Text()
		case *snbt.List:
			var lines []string
			for j := range v.Items {
				if s, ok := v.Items[j].Value.(*snbt.Scalar); ok {
					lines = append(lines, s.Text())
				}
			}
			e.Text = strings.Join(lines, "\n")
		}
		out = append(out, e)
	}
	return out
}
