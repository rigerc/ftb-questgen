package book

import (
	"strings"

	"ftb-questgen/internal/snbt"
)

// Chapter is one chapters/*.snbt file: the parsed document plus read-only
// typed views over the common fields. Unknown fields stay in the document.
type Chapter struct {
	Filename string // e.g. "welcome.snbt"

	raw docFile
}

// Doc returns the chapter's full parsed document.
func (c Chapter) Doc() *snbt.Compound { return c.raw.doc }

// Bytes re-emits the chapter file exactly as loaded. Because the document
// model preserves all trivia, this is byte-identical to the source file (the
// M1 acceptance), so consumers can audit the verbatim text without a second
// read: internal/gates' three lexical audits (R7 comma lines, R9 templating
// residue, R13 unloadable ids) scan this text and compute line numbers from
// it, while every structural rule reads the parsed document.
func (c Chapter) Bytes() []byte { return c.raw.bytes() }

// RawID returns the chapter's id exactly as written (e.g. "1B1B1B1B1B1B1B1B",
// but also "-" or "#..." where FTB's parseCodeString means "no id").
func (c Chapter) RawID() string { return scalarText(c.raw.doc, "id") }

// ID returns the chapter's id normalized: "-" and "#..."-prefixed values —
// which FTB reads as "no id" and regenerates (PLAN.md §1.6) — come back as
// "". Such forms are tolerated on read and never emitted (AGENTS.md #2).
func (c Chapter) ID() string { return normalizeID(c.RawID()) }

// Group returns the chapter's group id (raw text; empty when absent).
func (c Chapter) Group() string { return scalarText(c.raw.doc, "group") }

// Title returns the chapter's inline title (empty for lang-style books,
// where the title lives in lang/<locale>.snbt).
func (c Chapter) Title() string { return scalarText(c.raw.doc, "title") }

// Icon returns the chapter's icon value (raw text).
func (c Chapter) Icon() string { return scalarText(c.raw.doc, "icon") }

// Order returns the chapter's order_index.
func (c Chapter) Order() (int, bool) { return scalarInt(c.raw.doc, "order_index") }

// Quests returns the chapter's quests in document order.
func (c Chapter) Quests() []Quest {
	return listCompounds(c.raw.doc, "quests", func(doc *snbt.Compound) Quest {
		return Quest{doc: doc}
	})
}

// Quest is one quest object inside a chapter.
type Quest struct {
	doc *snbt.Compound
}

// Doc returns the quest's full parsed document.
func (q Quest) Doc() *snbt.Compound { return q.doc }

// RawID returns the quest's id exactly as written.
func (q Quest) RawID() string { return scalarText(q.doc, "id") }

// ID returns the quest id normalized: "-" and "#..." become "".
func (q Quest) ID() string { return normalizeID(q.RawID()) }

// Title returns the quest's inline title.
func (q Quest) Title() string { return scalarText(q.doc, "title") }

// Tasks returns the quest's task objects.
func (q Quest) Tasks() []Node {
	return listCompounds(q.doc, "tasks", func(doc *snbt.Compound) Node {
		return Node{doc: doc}
	})
}

// Rewards returns the quest's reward objects.
func (q Quest) Rewards() []Node {
	return listCompounds(q.doc, "rewards", func(doc *snbt.Compound) Node {
		return Node{doc: doc}
	})
}

// Dependencies returns the quest's dependency ids (raw strings, ids inside
// the same chapter).
func (q Quest) Dependencies() []string {
	v, ok := q.doc.Get("dependencies")
	if !ok {
		return nil
	}
	list, ok := v.(*snbt.List)
	if !ok {
		return nil
	}
	var out []string
	for i := range list.Items {
		if s, ok := list.Items[i].Value.(*snbt.Scalar); ok {
			out = append(out, s.Text())
		}
	}
	return out
}

// Node is a generic embedded object (a task or a reward).
type Node struct {
	doc *snbt.Compound
}

// Doc returns the node's full parsed document.
func (n Node) Doc() *snbt.Compound { return n.doc }

// Type returns the node's type field (e.g. "checkmark", "item", "choice").
func (n Node) Type() string { return scalarText(n.doc, "type") }

// TableID returns the node's raw table_id text (an unquoted decimal long in
// real books, e.g. 2492709722703021786L) and whether the field is present.
func (n Node) TableID() (string, bool) {
	t := scalarText(n.doc, "table_id")
	return t, t != ""
}

// Group is one entry of chapter_groups.snbt.
type Group struct {
	doc *snbt.Compound
}

// Doc returns the group's full parsed document.
func (g Group) Doc() *snbt.Compound { return g.doc }

// RawID returns the group's id exactly as written.
func (g Group) RawID() string { return scalarText(g.doc, "id") }

// ID returns the group id normalized: "-" and "#..." become "".
func (g Group) ID() string { return normalizeID(g.RawID()) }

// Table is one reward_tables/*.snbt file.
type Table struct {
	Filename string

	raw docFile
}

// Doc returns the table's full parsed document.
func (t Table) Doc() *snbt.Compound { return t.raw.doc }

// Bytes re-emits the table's file verbatim (same contract as Chapter.Bytes:
// the lexical audits in internal/gates scan this text).
func (t Table) Bytes() []byte { return t.raw.bytes() }

// RawID and ID mirror the chapter id rules (the table's own id).
func (t Table) RawID() string { return scalarText(t.raw.doc, "id") }

// ID returns the table id normalized: "-" and "#..." become "".
func (t Table) ID() string { return normalizeID(t.RawID()) }

// scalarText returns a scalar field's decoded text, or "" when the field is
// missing or not a scalar.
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

func scalarInt(doc *snbt.Compound, key string) (int, bool) {
	v, ok := doc.Get(key)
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

func listCompounds[V any](doc *snbt.Compound, key string, wrap func(*snbt.Compound) V) []V {
	v, ok := doc.Get(key)
	if !ok {
		return nil
	}
	list, ok := v.(*snbt.List)
	if !ok {
		return nil
	}
	var out []V
	for i := range list.Items {
		if item, ok := list.Items[i].Value.(*snbt.Compound); ok {
			out = append(out, wrap(item))
		}
	}
	return out
}

// normalizeID maps FTB's "no id" forms to "": a bare "-" or a "#..."-prefixed
// value (PLAN.md §1.6). Everything else is returned unchanged.
func normalizeID(raw string) string {
	if raw == "-" || strings.HasPrefix(raw, "#") {
		return ""
	}
	return raw
}
