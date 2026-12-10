package gates

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"ftb-questgen/internal/snbt"
)

// Object collection: one pass over a chapter's document that classifies every
// id-bearing object exactly as snbt_lint.collect_ids does with its regexes,
// minus the line-window heuristics (each divergence is documented at the rule
// that owns it).
type objKind int

const (
	kindObject objKind = iota // chapter, quest, quest_link, unknown object
	kindTask                  // task/reward: has a quoted `type` field
)

type object struct {
	id     string // decoded id text (quoted scalars only, as Python's ID_LINE)
	kind   objKind
	file   string // owning chapter filename
	isRoot bool   // the chapter's own id
}

// walk visits every compound in a value, pre-order. inImages marks the
// subtree of an `images` field: decorative image entries carry ids and
// x/y but are never quests (PLAN.md §0 fact table), so their ids are
// excluded from every rule — the structural replacement for the Python
// script's ±7-line `image:`-proximity window, which over-excludes (it
// swallows the first quest seven lines below an image block; the donor
// fixture shows it).
func walk(v snbt.Value, inImages bool, visit func(comp *snbt.Compound, inImages bool)) {
	switch x := v.(type) {
	case *snbt.Compound:
		visit(x, inImages)
		for i := range x.Fields {
			f := &x.Fields[i]
			walk(f.Value, inImages || f.Key == "images", visit)
		}
	case *snbt.List:
		for i := range x.Items {
			walk(x.Items[i].Value, inImages, visit)
		}
	}
}

// quotedField returns the decoded text of a *quoted* string field. Python's
// ID_LINE / TYPE_FIELD / DEP_ITEM / REWARD_TABLE_REF all require quotes, so
// unquoted tokens are invisible to the oracle and stay invisible here.
func quotedField(doc *snbt.Compound, key string) (string, bool) {
	v, ok := doc.Get(key)
	if !ok {
		return "", false
	}
	s, ok := v.(*snbt.Scalar)
	if !ok || s.Kind != snbt.KindString {
		return "", false
	}
	return s.Text(), true
}

// rawField returns a scalar field's verbatim source text, quotes and
// suffixes included — the form Python's `[^\s}]+` capture sees.
func rawField(doc *snbt.Compound, key string) (string, bool) {
	v, ok := doc.Get(key)
	if !ok {
		return "", false
	}
	s, ok := v.(*snbt.Scalar)
	if !ok {
		return "", false
	}
	return s.Raw, true
}

// validID mirrors snbt_lint.valid_id: exactly 16 uppercase hex chars.
func validID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// looksLikeObjectID mirrors snbt_lint.looks_like_object_id: a value that is
// trying to be an object id rather than a namespaced item id.
func looksLikeObjectID(v string) bool {
	if strings.ContainsAny(v, ": ") {
		return false
	}
	if validID(v) {
		return true
	}
	return len(v) != 16 || isHexish(v)
}

func isHexish(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// stripColorCodes mirrors snbt_lint.STRIP_CODES: it removes valid `&` codes
// (and only valid ones — an invalid code such as &g survives, which is what
// R3's blank-title check is about).
func stripColorCodes(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '&' && i+1 < len(s) {
			c := s[i+1]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if strings.IndexByte("0123456789abcdefklmnor", c) >= 0 {
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// tableLong mirrors snbt_lint.table_long / merge_book.table_long: the signed
// 64-bit value FTB Quests stores for a reward table id. Table ids are uids
// into the same book (restamp_book leaves them untouched — they are not
// object ids and are deliberately not routed through ids.Parse): the hex is
// parsed wide and a value >= 2^63 wraps to its signed form, exactly as the
// game stores it. A chapter's decimal `table_id: N` matches the table whose
// hex id wraps to N.
func tableLong(hexID string) (int64, error) {
	v, err := strconv.ParseUint(hexID, 16, 64)
	if err != nil {
		return 0, err
	}
	if v >= 1<<63 {
		// signed wrap: v - 2^64 == (v - 2^63) + MinInt64
		return int64(v-1<<63) + math.MinInt64, nil
	}
	return int64(v), nil
}

// lineAt returns the 1-based line of a byte offset in text.
func lineAt(text []byte, offset int) int {
	n := 1
	for i := 0; i < offset && i < len(text); i++ {
		if text[i] == '\n' {
			n++
		}
	}
	return n
}

// The Python oracle's lexical audit pattern for R9 (snbt_lint.py RESIDUE),
// applied to the re-emitted file text — an audit of finished text, not an
// SNBT parser.
var residuePattern = regexp.MustCompile(`__R\d+__`)

// todoPattern is the TODO-prose placeholder form the generator emits
// (PLAN.md §8: description lines as `TODO:<key>` tokens). It rides R9 (WARN)
// per the M6 row — R20 is taken by the silent-task-type rule — and is
// scanned over chapters and lang files exactly like the residue pattern.
// The key part is `[A-Za-z0-9_.\-]+` so ordinary prose containing "TODO:"
// mid-sentence still flags (any placeholder we emit has a key), while a
// trailing colon alone does not.
var todoPattern = regexp.MustCompile(`TODO:[A-Za-z0-9_.\-]+`)
