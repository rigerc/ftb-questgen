// Package snbt parses and writes the SNBT (Stringified NBT) text format used
// by FTB Quests for chapters, chapter groups, lang files and reward tables.
//
// The document model is trivia-preserving: every run of whitespace, comments
// and stray separator commas between tokens is captured verbatim (field leads,
// infixes, close trails, empty-container gaps), so a parse → re-emit cycle of
// an untouched file is byte-identical by construction. This is the M1
// acceptance (PLAN.md §7) and it is a hard rule (AGENTS.md #5): a re-emit of a
// parsed book must be byte-identical before any edit.
//
// Parsing is a hand-written tokenizer + recursive descent over the raw bytes —
// never regex (AGENTS.md #2). Scalar tokens keep their exact source text, so
// unquoted decimal longs (`table_id: 2492709722703021786L`), `1.5d` doubles,
// `1b` bytes and `-`/`#`-prefixed "no id" strings all survive untouched.
// Fields are preserved in document order, including fields the book model
// does not understand.
//
// This package is deliberately format-only: it has no book semantics. The
// typed views live in internal/book.
package snbt

import (
	"fmt"
	"strconv"
)

// Kind classifies a scalar token by its source form.
type Kind int

const (
	KindString Kind = iota // quoted string ("...")
	KindInt                // bare integer (42)
	KindLong               // integer with L/l suffix (128L)
	KindDouble             // number with d/D suffix (-0.75d, 2d)
	KindFloat              // number with f/F suffix (1.5f)
	KindShort              // integer with s/S suffix
	KindByte               // integer with b/B suffix (1b)
	KindBool               // true / false
	KindIdent              // any other unquoted token (item, minecraft:stone)
)

func (k Kind) String() string {
	switch k {
	case KindString:
		return "string"
	case KindInt:
		return "int"
	case KindLong:
		return "long"
	case KindDouble:
		return "double"
	case KindFloat:
		return "float"
	case KindShort:
		return "short"
	case KindByte:
		return "byte"
	case KindBool:
		return "bool"
	case KindIdent:
		return "ident"
	default:
		return "unknown"
	}
}

// Scalar is an atomic value. Raw is the exact source text (including the
// quotes and escapes of a string), which is what gets re-emitted — byte
// fidelity beats interpretation. The decoded form is available through Text,
// Int64, Float64 and Bool.
//
// A Scalar whose Kind is KindString stores the unescaped text lazily-computed
// from Raw; the text field caches it.
type Scalar struct {
	Kind Kind
	Raw  string

	text string // decoded string text, filled lazily for KindString
}

// Text returns the decoded value: the unescaped contents for a string, the
// token text for any other kind.
func (s Scalar) Text() string {
	if s.Kind != KindString {
		return s.Raw
	}
	if s.text == "" && len(s.Raw) >= 2 {
		s.text = unescapeString(s.Raw)
	}
	return s.text
}

// Int64 reads an integer value. It accepts int, long, short and byte kinds;
// the suffix is stripped before parsing. A value that overflows int64 (e.g. a
// high-bit hex id written as decimal) keeps its Raw text but fails here —
// ids are typed in internal/ids from M2, never reinterpreted silently.
func (s Scalar) Int64() (int64, error) {
	switch s.Kind {
	case KindInt:
		return strconv.ParseInt(s.Raw, 10, 64)
	case KindLong, KindShort, KindByte:
		return strconv.ParseInt(s.Raw[:len(s.Raw)-1], 10, 64)
	default:
		return 0, errNot("integer", s.Kind)
	}
}

// Float64 reads a floating-point value. It accepts double, float, int and
// long kinds.
func (s Scalar) Float64() (float64, error) {
	switch s.Kind {
	case KindDouble, KindFloat:
		return strconv.ParseFloat(s.Raw[:len(s.Raw)-1], 64)
	case KindInt:
		v, err := strconv.ParseInt(s.Raw, 10, 64)
		return float64(v), err
	case KindLong:
		v, err := strconv.ParseInt(s.Raw[:len(s.Raw)-1], 10, 64)
		return float64(v), err
	default:
		return 0, errNot("number", s.Kind)
	}
}

// Bool reads a boolean value: true/false, or a 1b/0b byte as FTB Library
// sometimes writes booleans.
func (s Scalar) Bool() (bool, error) {
	switch s.Kind {
	case KindBool:
		return s.Raw == "true", nil
	case KindByte:
		switch s.Raw {
		case "1b", "1B":
			return true, nil
		case "0b", "0B":
			return false, nil
		}
		return false, errNot("boolean", s.Kind)
	default:
		return false, errNot("boolean", s.Kind)
	}
}

func errNot(want string, got Kind) error {
	return fmt.Errorf("snbt: %s value is not a %s", got, want)
}

// Value is a parsed SNBT value: *Compound, *List or *Scalar.
type Value interface {
	isSNBTValue()
}

// File is a parsed SNBT document: one root value plus the trivia around it.
type File struct {
	Lead  string // trivia before the root value (rare; usually empty)
	Root  Value
	Trail string // trivia after the root value (usually the final newline)
}

// Bytes re-emits the file. For an unmodified parsed document the result is
// byte-identical to the input.
func (f File) Bytes() []byte {
	b := make([]byte, 0, len(f.Lead)+len(f.Trail)+64)
	b = append(b, f.Lead...)
	b = appendValue(b, f.Root)
	b = append(b, f.Trail...)
	return b
}

// Compound is { key: value ... }. Fields keep document order. All trivia is
// stored verbatim and re-emitted as-is.
type Compound struct {
	// Gap is the content between '{' and '}' when the compound has no
	// fields (" " for the written form "{ }", "" for "{}").
	Gap string
	// CloseTrail is the trivia between the last field's value and '}'.
	// For the common multi-line form this is the newline before the brace.
	CloseTrail string
	Fields     []Field
}

func (*Compound) isSNBTValue() {}

func (*Scalar) isSNBTValue() {}

// Field is one key: value pair.
type Field struct {
	// Lead is the trivia before the key: whitespace, comments and any stray
	// separator commas. For the first field this is the gap after '{'; for
	// later fields the newline + indentation before the key.
	Lead string
	Key  string // decoded key
	// KeyRaw is the verbatim key token: quoted (with escapes) when the key
	// was quoted, identical to Key otherwise.
	KeyRaw   string
	KeyTrail string // trivia between key and ':'
	Infix    string // trivia between ':' and the value (usually " ")
	Value    Value
}

// Get returns the first field named key (exact match on the decoded key).
func (c *Compound) Get(key string) (Value, bool) {
	for i := range c.Fields {
		if c.Fields[i].Key == key {
			return c.Fields[i].Value, true
		}
	}
	return nil, false
}

// List is [ item item ... ]. Entries are usually newline-separated; inline
// lists (and inline compounds inside them) are also valid and preserved.
type List struct {
	// Gap is the content between '[' and ']' when the list has no items
	// (" " for the written form "[ ]", "" for "[]").
	Gap string
	// CloseTrail is the trivia between the last item and ']'.
	CloseTrail string
	Items      []Item
}

func (*List) isSNBTValue() {}

// Item is one list entry.
type Item struct {
	// Lead is the trivia before this item; for the first item the gap after
	// '['. Empty for the first item of an inline list.
	Lead  string
	Value Value
}
