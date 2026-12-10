// Package ids handles FTB Quests object ids: 16-hex renderings of signed
// 64-bit longs that must stay below 2^63 to load.
//
// Why the rule exists (AGENTS.md #1, PLAN.md §1.2): FTB Quests parses an id
// with Long.parseLong(s, 16) and swallows the overflow — parseHexId returns
// empty, parseCodeString returns 0 — so an id whose first hex digit is 8–F
// (i.e. >= 2^63) is silently discarded and REGENERATED on load. A regenerated
// chapter loses its `group:`, a regenerated quest orphans every
// `quest.<id>.*` lang key, and saved progress detaches. The parser never
// rejects the id, so our tooling must: Parse returns an error for a high-bit
// id, never a wrapped value, and the lint (internal/gates R13) reports it as
// a hard finding.
//
// The ID type is distinct (not a plain uint64/int64/string) so the 2^63 rule
// cannot be violated by accident: there is no path from raw book text to an
// ID that does not go through Parse, and New mints in [2, 2^63) — the domain
// FTB itself mints in (Math.abs(RAND.nextLong()), with 0 and 1 reserved).
//
// Determinism: minting is sha256 over (key, seed) — never crypto/rand, never
// the clock (AGENTS.md #5). Same key + seed ⇒ same id.
//
// Reference behavior (read as reference, never ported — PLAN.md §0):
//
//	ftb_ids.py  is_loadable / safe_hexid / new_id / find_unloadable
//	            (the parity vectors in ids_test.go are computed from it)
//	restamp_book.py  build_remap ("<key>:<old id>" messages)
package ids

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The two patterns ftb_ids.find_unloadable scans with. These are lexical
// audits over finished text (an id audit, not SNBT parsing — AGENTS.md #2
// forbids regex *parsers*; the SNBT document model in internal/snbt is the
// parser). QUOTED_ID/LANG_ID below are the verbatim mirrors of
// ftb_ids.py's QUOTED_ID and LANG_ID.
var (
	quotedID  = regexp.MustCompile(`"([0-9A-Fa-f]{16})"`)
	langIDKey = regexp.MustCompile(`(?m)^\s*(?:chapter_group|chapter|quest)\.([0-9A-Fa-f]{16})\.`)
)

// Max is the largest id FTB Quests can parse: 2^63 - 1.
const Max ID = (1 << 63) - 1

// ID is an FTB Quests object id in [0, 2^63). 0 and 1 are loadable but
// reserved (FTB skips them when minting); Parse accepts them because real
// books use 0000000000000000 as the default-group sentinel.
type ID uint64

// Parse parses a 16-hex id string (upper or lower case — FTB's
// Long.parseLong(s, 16) is case-insensitive) and rejects anything that is
// not exactly that: a high-bit id is an error, never a wrapped value.
//
// The "no id" forms — a bare `-` and `#`-prefixed strings (PLAN.md §1.6,
// FTB's parseCodeString) — are NOT ids and are rejected here with ErrNoID.
// They mean "no id" to the game; the book layer (internal/book, M1)
// normalizes both to "" on read and keeps the raw text, and the lint skips
// them, so Parse should never see one through that path. Decision recorded
// here to settle the M1 open question: Parse is strict, no-id forms are
// handled upstream of it, and nothing re-wraps a high-bit id silently.
func Parse(s string) (ID, error) {
	if s == "-" || strings.HasPrefix(s, "#") {
		return 0, fmt.Errorf("ids: %q is a no-id form (%w), not an id", s, ErrNoID)
	}
	if len(s) != 16 {
		return 0, fmt.Errorf("ids: %q is not a 16-hex id", s)
	}
	v, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		return 0, fmt.Errorf("ids: %q is not a 16-hex id: %w", s, err)
	}
	if v > uint64(Max) {
		return 0, fmt.Errorf("ids: %q is >= 2^63 — FTB Quests would discard and regenerate it on load", s)
	}
	return ID(v), nil
}

// ErrNoID marks the `-` and `#`-prefixed "no id" forms (PLAN.md §1.6).
var ErrNoID = errors.New("no id")

// Hex renders the id the way FTB Quests writes ids: %016X.
func (id ID) Hex() string {
	return fmt.Sprintf("%016X", uint64(id))
}

func (id ID) String() string { return id.Hex() }

// Loadable reports whether the id parses as a signed 64-bit long (< 2^63),
// i.e. whether FTB Quests would keep it on load.
func (id ID) Loadable() bool { return id <= Max }

// New mints a deterministic id in [2, 2^63): sha256 over "key\x1fseed",
// first 16 hex digits (= the high 64 bits), sign bit masked, then bumped out
// of {0, 1}. The \x1f separator keeps ("a:b", "c") and ("a", "b:c") distinct.
//
// This mirrors ftb_ids.new_id(seed) except for the bump: Python only lifts a
// 0 to 1, while New lifts anything below 2 to 2 — FTB itself never mints 0 or
// 1 (Math.abs(RAND.nextLong()) with both reserved), and a minted id of 1
// would be indistinguishable from the reserved sentinel. The divergence
// needs a sha256 collision on the masked value (p ≈ 2^-62) to matter.
func New(key, seed string) ID {
	v := maskHash(key + "\x1f" + seed)
	if v < 2 {
		v = 2
	}
	return ID(v)
}

// Restamp derives the replacement id for an old id, mirroring
// restamp_book.build_remap: the hash message is "<key>:<old>", so a re-run
// with the same key is stable, two different keys never collide, and the
// result stays loadable.
//
// oldHex is the old id exactly as written in the book (restamping covers
// every 16-hex string, including lower-case or high-bit ids that Parse would
// reject — those are precisely the ids that need restamping). A non-empty
// seed is appended after another \x1f so two runs over the same book with
// different seeds stay distinct; the empty seed reproduces the Python
// message byte-for-byte, which is what keeps the restamped goldens
// (testdata/books/merged) reproducible.
//
// The bump mirrors Python's `or 1` (only 0 is lifted) rather than New's —
// restamp parity with the Python toolchain is pinned by test vectors.
func Restamp(oldHex, key, seed string) ID {
	msg := key + ":" + oldHex
	if seed != "" {
		msg += "\x1f" + seed
	}
	v := maskHash(msg)
	if v == 0 {
		v = 1
	}
	return ID(v)
}

// maskHash returns the first 16 hex digits of sha256(msg) with the sign bit
// masked off — the exact arithmetic ftb_ids.new_id performs.
func maskHash(msg string) ID {
	sum := sha256.Sum256([]byte(msg))
	return ID(binary.BigEndian.Uint64(sum[:8]) & uint64(Max))
}

// Repair clears the sign bit on an existing id so FTB's parser accepts it —
// ftb_ids.safe_hexid. Ids with the top bit set were never loadable, so
// nothing can be attached to them; masking is lossless in practice. An id
// that masks to 0 becomes 1, as in the Python reference. Input is any hex
// string up to 64 bits (upper or lower case); anything else is an error.
func Repair(hex string) (string, error) {
	v, err := strconv.ParseUint(hex, 16, 64)
	if err != nil {
		return "", fmt.Errorf("ids: cannot repair %q: %w", hex, err)
	}
	v &= uint64(Max)
	if v == 0 {
		v = 1
	}
	return fmt.Sprintf("%016X", v), nil
}

// IsLoadable mirrors ftb_ids.is_loadable: exactly 16 UPPERCASE hex chars
// whose value is < 2^63. (Parse is the lenient, typed path; IsLoadable is
// the strict on-disk format check the merge/restamp tooling asserts.)
func IsLoadable(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	v, err := strconv.ParseUint(s, 16, 64)
	return err == nil && v <= uint64(Max)
}

// ScanUnloadable returns every high-bit id mentioned in text — quoted
// 16-hex ids and lang-key prefixes (`quest.<id>.`, `chapter.<id>.`,
// `chapter_group.<id>.`) — sorted and distinct. Mirror of
// ftb_ids.find_unloadable; internal/gates R13 reports each as a hard
// finding.
func ScanUnloadable(text string) []string {
	var found []string
	seen := map[string]bool{}
	collect := func(id string) {
		if !seen[id] {
			seen[id] = true
			found = append(found, id)
		}
	}
	for _, m := range quotedID.FindAllStringSubmatch(text, -1) {
		collect(m[1])
	}
	for _, m := range langIDKey.FindAllStringSubmatch(text, -1) {
		collect(m[1])
	}
	var out []string
	for _, id := range found {
		if v, err := strconv.ParseUint(id, 16, 64); err == nil && v > uint64(Max) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}
