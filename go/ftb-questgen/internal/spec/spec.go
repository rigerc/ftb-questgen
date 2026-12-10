// Package spec defines the quest spec: the reviewable, buildable description
// of one mod's questline (PLAN.md §2, §6.7, §8).
//
// A spec is DATA, not a book (§6.12): `generate` (M7) emits one per mod, a
// human reviews and edits it, and `build` turns it into a donor book. It is
// never a mergeable file itself. JSON in M4 (stdlib encoding/json); YAML
// arrives in M8 and is the one planned dependency addition — the model below
// is deliberately format-neutral so that swap is a decoder change.
//
// Strictness: unknown keys are ERRORS at every level (§6.7) — a typo'd field
// must never silently vanish from the built book. Task and reward objects
// validate against internal/schema's registry (type known, required fields
// present, no unknown fields, shapes conformant); `auto`/`team_reward` pass
// through on rewards; item rewards carry `count`/`random_bonus` and accept
// the item id as a string or an object.
//
// Ids: a spec carries no object ids. Quests are named with spec-local ids
// (used by `dependencies` and error messages), and build computes the real
// qid-scheme ids from position (internal/qid; PLAN.md §8 Ids). The one id
// the spec carries is the qid MODULE number — generated content claims the
// reserved block 0x70–0x7F, one module per generated chapter line.
//
// Determinism: decode and validation are pure functions of the input bytes;
// nothing here reads the clock, the environment or the network, and no
// output depends on map iteration order (AGENTS.md #5). Validation is
// idempotent — Validate(sp) twice gives the same findings.
//
// Prose: titles may be omitted (build templates them from the first item
// task's item name); description lines are free strings and drafts carry
// `TODO:<key>` placeholder tokens, which the lint flags as templating
// residue (R9, WARN) if they reach a book — by design, until authored.
package spec

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"ftb-questgen/internal/schema"
)

// SchemaName is the value the spec's optional `schema` marker must carry.
const SchemaName = "questgen-spec/1"

// DefaultModule is the qid module used when neither the spec nor the CLI
// names one (PLAN.md §8: `--module`, default 0x70).
const DefaultModule = 0x70

// DefaultLocale is the lang locale used when the spec does not name one.
const DefaultLocale = "en_us"

// Spec is one decoded spec document.
type Spec struct {
	Schema string // optional marker; when present it must be SchemaName
	// Target selects the emission vocabulary (QUESTLOG-PLAN.md §1 "Spec
	// vocabulary"). Omitted decodes as TargetFTB, so every pre-Questlog
	// spec is byte-compatible; one target per spec, never both.
	Target    schema.Target
	Module    int // 0 with ModuleSet false → DefaultModule at build
	ModuleSet bool
	Locale    string // "" → DefaultLocale (lang-style books)
	Chapters  []*Chapter
	Tables    []*Table // spec-level tables; the module-wide namespace is this plus chapter- and quest-level blocks, in document order
}

// Chapter is one output chapter (one chapters/<filename>.snbt file).
type Chapter struct {
	Filename     string // file stem, [a-z0-9][a-z0-9_-]*
	Number       int    // chapter slot 1–255; 0 → 1-based position in document order
	NumberSet    bool
	Title        string // optional → templated at build
	Subtitle     string // optional; inline-style: chapter `subtitle` list; lang-style: chapter.<id>.chapter_subtitle
	GroupTitle   string // optional; the chapter group's display title
	Icon         string // optional item id, emitted as the icon object
	DefaultShape string // default_quest_shape; "" → empty string in the book (FTB's default)
	HideDeps     bool   // default_hide_dependency_lines
	HideDepsSet  bool
	Quests       []*Quest
	Tables       []*Table // chapter-level authored tables (module-wide namespace)
	// Questlog target chapter fields (QUESTLOG-PLAN.md §4). Title carries
	// the Questlog `name` and Number maps to `order`; the FTB emitter never
	// reads these, and the Questlog decoder never sets the FTB fields above.
	Translatable      bool
	TranslatableSet   bool
	DefaultChapter    bool
	DefaultChapterSet bool
	Hidden            bool
	HiddenSet         bool
	HideWhenEmpty     bool
	HideWhenEmptySet  bool
	// OrderIndex is derived at build (0-based document position), not authored.
}

// Quest is one quest inside a chapter.
type Quest struct {
	ID           string // spec-local name, [a-z0-9][a-z0-9_.-]*, unique in the chapter
	Title        string // optional → templated from the first item task
	Subtitle     string // optional → templated when the quest's task is an item task
	Icon         string // optional item id
	Shape        string // optional quest shape
	Size         float64
	SizeSet      bool
	Description  []string // prose lines; drafts carry TODO:<key> tokens
	Dependencies []string // spec-local quest ids, same chapter only
	Tasks        []*Object
	Rewards      []*Object
	Tables       []*Table // quest-level authored tables (module-wide namespace)

	// Questlog target (QUESTLOG-PLAN.md §4). Objectives play the role of
	// Tasks (KindObjective); Dependencies are kept as authored and lowered
	// to successor-side quest_complete requirements in QL4. The bool
	// fields are the Questlog-only quest flags the emitter passes through;
	// the *Set companions distinguish "absent" from "false" so a re-emit
	// does not invent a value. `Order` is the deprecated legacy alias for
	// SortOrder — decode accepts it, Validate warns.
	Objectives           []*Object
	SortOrder            int
	SortOrderSet         bool
	Order                int
	OrderSet             bool
	Hidden               bool
	HiddenSet            bool
	HideWhenCompleted    bool
	HideWhenCompletedSet bool
	Repeatable           bool
	RepeatableSet        bool
	Global               bool
	GlobalSet            bool
	IncludeInMain        bool
	IncludeInMainSet     bool
	ToastOnUnlock        bool
	ToastOnUnlockSet     bool
	ToastOnComplete      bool
	ToastOnCompleteSet   bool
	ShowPopupOnUnlock    bool
	ShowPopupOnUnlockSet bool
}

// Table is one authored reward table — a `tables:` block. The block may sit
// at spec, chapter or quest level; the namespace it names is module-wide
// (reward-table ids are CC=00, PLAN.md §8), and any quest's table-backed
// reward may reference any name in it.
type Table struct {
	Name        string // the name `table:` refs use, and the default filename stem
	Filename    string // "" → Name
	Title       string // optional
	UseTitle    bool
	UseTitleSet bool
	Icon        string // optional item id
	LootSize    int    // 0 → 1 at build
	EmptyWeight int    // 0 default
	Rewards     []*Object
}

// Object is one task, reward or table-entry object: its registry type plus
// its fields, decoded and shape-checked against the registry.
type Object struct {
	Kind   schema.Kind
	Type   string
	Fields []Field // sorted by name (deterministic; the writer re-sorts canonically anyway)
}

// Field is one named, decoded value.
type Field struct {
	Name  string
	Value Value
}

// Has reports whether the object carries the named field.
func (o *Object) Has(name string) bool {
	_, ok := o.Field(name)
	return ok
}

// Field returns the named field.
func (o *Object) Field(name string) (Field, bool) {
	for _, f := range o.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return Field{}, false
}

// StringValue reads a field's value as a string.
func (o *Object) StringValue(name string) string {
	f, ok := o.Field(name)
	if !ok {
		return ""
	}
	s, ok := f.Value.(String)
	if !ok {
		return ""
	}
	return string(s)
}

// IntValue reads a field's value as an int (0 when absent).
func (o *Object) IntValue(name string) int64 {
	f, ok := o.Field(name)
	if !ok {
		return 0
	}
	switch v := f.Value.(type) {
	case Int:
		return int64(v)
	case Float:
		return int64(v)
	}
	return 0
}

// ItemOf resolves the object's `item` field to an item id and optional
// count, in either the string or the object form.
func (o *Object) ItemOf() (string, *int64, bool) {
	return o.ItemOfNamed("item")
}

// ItemOfNamed resolves any item-ref field (the reward item and the task
// item both decode to String / ItemRef / Item).
func (o *Object) ItemOfNamed(name string) (string, *int64, bool) {
	f, ok := o.Field(name)
	if !ok {
		return "", nil, false
	}
	switch v := f.Value.(type) {
	case String:
		return string(v), nil, true
	case *ItemRef:
		if v.Obj != nil {
			return v.Obj.ID, v.Obj.Count, true
		}
		return v.ID, nil, true
	case *Item:
		return v.ID, v.Count, true
	}
	return "", nil, false
}

// Value is one decoded spec field value.
type Value interface{ isSpecValue() }

// String is a decoded string value.
type String string

// Int is a decoded integer value (JSON numbers without a fraction part).
type Int int64

// Float is a decoded floating-point value.
type Float float64

// Bool is a decoded boolean value.
type Bool bool

// Item is the item object form: `{ "id": "minecraft:x", "count": 2 }`.
type Item struct {
	ID    string
	Count *int64
}

// ItemRef is the item-by-id field in either form; Obj is set when the spec
// used the object form (so `random_bonus`-style object payloads survive
// round trips through review).
type ItemRef struct {
	ID  string
	Obj *Item
}

// Triple is a three-number position value.
type Triple struct{ X, Y, Z int64 }

// RawJSON is a structurally validated JSON value kept verbatim. The Questlog
// shapes that are JSON documents rather than scalars (item predicates,
// component matchers, renderables, nested objective/reward lists, bounds)
// are checked deeply by the decoder and stored as authored so the review
// artifact round-trips; the canonical Questlog writer (Q3) owns output
// key order and formatting.
type RawJSON struct{ Raw json.RawMessage }

func (String) isSpecValue()   {}
func (Int) isSpecValue()      {}
func (Float) isSpecValue()    {}
func (Bool) isSpecValue()     {}
func (*Item) isSpecValue()    {}
func (*ItemRef) isSpecValue() {}
func (Triple) isSpecValue()   {}
func (RawJSON) isSpecValue()  {}

// tableRef reports whether the object is table-backed (its registry has a
// ShapeTable field) — those resolve against the module-wide namespace.
func (o *Object) tableRef() bool {
	ty, ok := schema.Lookup(o.Kind, o.Type)
	if !ok {
		return false
	}
	f, ok := ty.Field("table")
	return ok && f.Shape == schema.ShapeTable
}

// Module-wide namespace lookup for `table:` refs.
type tableNamespace struct {
	names  []string // document order, for deterministic errors
	byName map[string]*Table
}

func (ns *tableNamespace) add(t *Table) {
	ns.names = append(ns.names, t.Name)
	ns.byName[t.Name] = t
}

func (ns *tableNamespace) lookup(name string) (*Table, bool) {
	t, ok := ns.byName[name]
	return t, ok
}

// The identifier patterns. Filenames are deliberately narrower than quest
// ids (no dots), because a filename becomes a file on every filesystem.
var (
	filenameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	nameRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)
	itemIDRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*:[a-z0-9/._-]+$`)
	// langLocaleRe is loose on purpose: any lowercase-locale-shaped token.
	langLocaleRe = regexp.MustCompile(`^[a-z0-9_]+$`)
)

func validItemID(s string) bool { return itemIDRe.MatchString(s) }

// itemIDError names the bad value for the validator's messages.
func itemIDError(where string, s string) error {
	return fmt.Errorf("%s: %q is not an item id (expected \"namespace:path\", e.g. \"minecraft:iron_ingot\")", where, s)
}

// errors is the ordered, de-duplicated list validators return.
type errors []error

func (es errors) err() error {
	if len(es) == 0 {
		return nil
	}
	msgs := make([]string, len(es))
	for i, e := range es {
		msgs[i] = e.Error()
	}
	return fmt.Errorf("%s", strings.Join(msgs, "\n"))
}
