// Package qid implements computed object ids on the FUQ qid scheme
// (PLAN.md §6.5, §8 Ids): every generated chapter, quest, task, reward,
// chapter group and reward table gets an id derived from where it sits —
//
//	7B MM CC TT AAAA BBBB
//	|  |  |  |  |    +--- index within the owner (task/reward/entry number)
//	|  |  |  |  +-------- owner index (which quest, or which table)
//	|  |  |  +------------ object type (see TypeCodes)
//	|  |  +---------------- chapter number within the module (00 = module-wide)
//	|  +-------------------- module number, 00–FF
//	+------------------------ library marker, constant
//
// The marker `7B` keeps every computed id's first hex digit at 7 or below, so
// each id serialises as a clean positive signed long (the AGENTS.md #1 /
// internal/ids [2, 2^63) domain by construction). Generated content claims the
// reserved module block 0x70–0x7F, so a generated id can never meet a FUQ
// library module (low numbers), another pack's content, or a hand-minted
// random id.
//
// Why a separate package rather than an internal/ids extension: internal/ids
// is the SEEDED sha256 path (New/Restamp) — whole-book restamps and foreign
// donors that are not on the scheme (PLAN.md §6.5). The computed scheme and
// the seeded scheme have different invariants, different reference
// implementations and different test-vector sets; folding one into the other
// would blur exactly the split the skill keeps between fuqids.py and
// restamp_book.py --seed. Both produce loadable ids and may be checked with
// ids.Parse.
//
// Reference implementations (read as reference, pinned by test vectors —
// PLAN.md §0; the vendored FUQ engine is the pin per §1):
//
//	FTBTeam/ftb-universal-questbook tools/qid.py   (MIT) — QID/ToLong/Parse,
//	                                               the scheme and its byte layout
//	skill/scripts/fuqids.py                        — parse_module, group_id,
//	                                               qid_table, REWARD_INDEX_BASE
//	                                               and the conservative
//	                                               chapter_remap (remap.go)
//	FUQ docs/MODULE-SPEC.md §4                     — allocation examples
//	                                               (reward index 11 for quest 1)
//
// Determinism: ids are a pure function of position — no seed, no clock, no
// randomness (AGENTS.md #5).
package qid

import (
	"fmt"
	"strconv"
)

// Marker is the constant first byte of every computed id.
const Marker = "7B"

// The object type codes (qid.py TYPES — stable forever; changing one
// renumbers shipped content).
const (
	KindChapterGroup = "chapter_group"
	KindChapter      = "chapter"
	KindQuest        = "quest"
	KindTask         = "task"
	KindReward       = "reward"
	KindRewardTable  = "reward_table"
	KindTableEntry   = "table_entry"
	KindLootCrate    = "loot_crate"
	KindImage        = "image"
	KindQuestLink    = "quest_link"
)

// TypeCodes maps the kind names to their two-digit type codes.
var TypeCodes = map[string]int{
	KindChapterGroup: 0x01,
	KindChapter:      0x02,
	KindQuest:        0x03,
	KindTask:         0x04,
	KindReward:       0x05,
	KindRewardTable:  0x06,
	KindTableEntry:   0x07,
	KindLootCrate:    0x08,
	KindImage:        0x09,
	KindQuestLink:    0x0A,
}

// Reserved for generated content (fuqids.py RESERVED_BLOCK): FUQ's library
// modules use the low numbers, so everything questgen computes claims the
// high block.
const (
	ReservedMin = 0x70
	ReservedMax = 0x7F
)

// RewardIndexBase is the index the reward numbering starts FROM
// (fuqids.py REWARD_INDEX_BASE): the first reward of a quest gets index
// base+1 = 11, so a reward id is visually distinct from its quest's task ids
// (which start at 1). qid.py's own allocation examples write
// `qid.py new 34 1 reward 1 11`.
const RewardIndexBase = 10

// QID computes the canonical id for one object, mirroring qid.py::qid.
//
//	module  — module number (0–255); generated content uses 0x70–0x7F
//	chapter — chapter number within the module, or 0 for module-wide objects
//	          (reward tables, chapter groups, table entries)
//	kind    — one of the Kind* constants (a TypeCodes key)
//	owner   — for tasks/rewards, the number of the quest that owns them; for
//	          table entries, the number of the reward table
//	index   — position within that owner, 1-based (0 for quests and chapters)
func QID(module, chapter int, kind string, owner, index int) (string, error) {
	code, ok := TypeCodes[kind]
	if !ok {
		return "", fmt.Errorf("qid: unknown object type %q", kind)
	}
	for _, c := range []struct {
		name  string
		value int
		limit int
	}{
		{"module", module, 0xFF},
		{"chapter", chapter, 0xFF},
		{"owner", owner, 0xFFFF},
		{"index", index, 0xFFFF},
	} {
		if c.value < 0 || c.value > c.limit {
			return "", fmt.Errorf("qid: %s must be between 0 and %d, got %d", c.name, c.limit, c.value)
		}
	}
	return fmt.Sprintf("%s%02X%02X%02X%04X%04X", Marker, module, chapter, code, owner, index), nil
}

// Parts is one computed id decomposed into its fields (qid.py::parse).
type Parts struct {
	Module  int
	Chapter int
	Type    string
	Owner   int
	Index   int
	Long    int64
}

// Parse decomposes a computed id (qid.py::parse): the id must be a valid
// 16-hex id that starts with the library marker. Non-library ids are an
// error, never a best-effort decomposition.
func Parse(hex string) (Parts, error) {
	if !IsLibraryID(hex) {
		return Parts{}, fmt.Errorf("qid: %q was not minted by this library", hex)
	}
	p := Parts{
		Module:  hexField(hex, 2),
		Chapter: hexField(hex, 4),
		Owner:   hexWord(hex, 8),
		Index:   hexWord(hex, 12),
	}
	code := hexField(hex, 6)
	for kind, c := range TypeCodes {
		if c == code {
			p.Type = kind
			break
		}
	}
	if p.Type == "" {
		p.Type = fmt.Sprintf("unknown(0x%02X)", code)
	}
	long, err := ToLong(hex)
	if err != nil {
		return Parts{}, err
	}
	p.Long = long
	return p, nil
}

// ToLong converts a hex id to the signed 64-bit long FTB uses for `table_id`
// (qid.py::to_long): quests reference reward tables numerically, so every
// reward table's long form is written into the quests that draw from it.
// Accepts any well-formed 16-hex id, upper or lower case.
func ToLong(hex string) (int64, error) {
	if !IsValidID(hex) {
		return 0, fmt.Errorf("qid: not a valid 16-char hex ID: %q", hex)
	}
	v, err := strconv.ParseUint(hex, 16, 64)
	if err != nil {
		return 0, fmt.Errorf("qid: not a valid 16-char hex ID: %q", hex)
	}
	if v >= 1<<63 {
		// uint64→int64 truncation is two's complement by Go's conversion
		// rules — exactly the wrap the Python computes as
		// unsigned - (1 << 64).
		return int64(v), nil
	}
	return int64(v), nil
}

// IsValidID reports whether s is a well-formed FTB Quests id (ours or
// anyone's): exactly 16 UPPERCASE hex characters, as qid.py's is_valid_id.
func IsValidID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' || c >= 'A' && c <= 'F' {
			continue
		}
		return false
	}
	return true
}

// IsLibraryID reports whether the id was minted by this library: a valid id
// carrying the marker byte (qid.py::is_library_id).
func IsLibraryID(s string) bool {
	return IsValidID(s) && s[:2] == Marker
}

// IsLoadable mirrors fuqids.is_loadable: the id parses as a positive signed
// long (first hex digit ≤ 7).
func IsLoadable(s string) bool {
	return IsValidID(s) && s[0] <= '7'
}

// GroupID is the chapter-group id for a generated chapter — a module-wide
// slot (CC = 00) whose index is the chapter number (fuqids.py::group_id).
func GroupID(module, chapterNo int) (string, error) {
	return QID(module, 0, KindChapterGroup, 0, chapterNo)
}

// TableID is the reward-table id for the module's k-th table — a module-wide
// slot (CC = 00), owner 0, index = the table number (fuqids.py::qid_table).
func TableID(module, tableNo int) (string, error) {
	return QID(module, 0, KindRewardTable, 0, tableNo)
}

// TableEntryID is the id of one entry (k-th reward) inside the module's
// tableNo-th table: type code table_entry, owner = the table number
// (qid.py: "for table entries, the index of the reward table").
func TableEntryID(module, tableNo, entryNo int) (string, error) {
	return QID(module, 0, KindTableEntry, tableNo, entryNo)
}

// ParseModule parses a module number from `0x70` or `112` (fuqids.py
// parse_module: int(text, 0)), rejecting anything outside 0–255.
func ParseModule(text string) (int, error) {
	v, err := strconv.ParseInt(text, 0, 64)
	if err != nil {
		return 0, fmt.Errorf("qid: module %q is not a number", text)
	}
	if v < 0 || v > 0xFF {
		return 0, fmt.Errorf("qid: module must be 0–255, got %d", v)
	}
	return int(v), nil
}

func hexField(hex string, byteOff int) int {
	v, _ := strconv.ParseUint(hex[byteOff:byteOff+2], 16, 64)
	return int(v)
}

func hexWord(hex string, off int) int {
	v, _ := strconv.ParseUint(hex[off:off+4], 16, 64)
	return int(v)
}
