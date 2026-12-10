package qid

import (
	"strings"
	"testing"

	"ftb-questgen/internal/snbt"
)

// The vectors below were produced by the pinned reference implementations
// (2026-12-10):
//
//	vendored FUQ tools/qid.py  — qid()/to_long()/parse()/is_library_id()
//	  (FTBTeam/ftb-universal-questbook, adopted by the canonical skill at
//	  pin c9ad273; PLAN.md §1)
//	skill/scripts/fuqids.py    — chapter_remap()/group_id()/qid_table()
//
// run with the module's own Python interpreter on the same inputs; the Go
// port must reproduce them exactly. Case A carries module 0x70 (the
// reserved block's first module) because that is the default
// `build --module` value.
func TestQIDPinnedVectors(t *testing.T) {
	cases := []struct {
		module, chapter, owner, index int
		kind                          string
		want                          string
	}{
		// qid.py docstring examples:
		{1, 2, 5, 0, KindQuest, "7B01020300050000"},
		{0, 0, 0, 3, KindRewardTable, "7B00000600000003"},
		// qid.py's other run (module 0x70 = 112):
		{112, 1, 0, 1, KindChapter, "7B70010200000001"},
		{112, 0, 0, 1, KindChapterGroup, "7B70000100000001"},
		{112, 0, 0, 1, KindRewardTable, "7B70000600000001"},
		{112, 1, 1, 0, KindQuest, "7B70010300010000"},
		{112, 1, 12, 0, KindQuest, "7B700103000C0000"},
		{112, 1, 1, 1, KindTask, "7B70010400010001"},
		{112, 1, 1, 2, KindTask, "7B70010400010002"},
		{112, 1, 12, 3, KindTask, "7B700104000C0003"},
		// fuqids: rewards start at REWARD_INDEX_BASE+1 = 11
		{112, 1, 1, 11, KindReward, "7B7001050001000B"},
		{112, 1, 3, 12, KindReward, "7B7001050003000C"},
		{112, 2, 0, 1, KindChapter, "7B70020200000001"},
		// qid.py extremes:
		{127, 255, 65535, 65535, KindQuest, "7B7FFF03FFFFFFFF"},
		{0, 0, 1, 14, KindTableEntry, "7B0000070001000E"},
	}
	for _, c := range cases {
		got, err := QID(c.module, c.chapter, c.kind, c.owner, c.index)
		if err != nil {
			t.Fatalf("QID(%d,%d,%s,%d,%d): %v", c.module, c.chapter, c.kind, c.owner, c.index, err)
		}
		if got != c.want {
			t.Errorf("QID(%d,%d,%s,%d,%d) = %s, want %s", c.module, c.chapter, c.kind, c.owner, c.index, got, c.want)
		}
	}
}

func TestQIDErrors(t *testing.T) {
	cases := []struct {
		name                          string
		module, chapter, owner, index int
		kind                          string
		wantIn                        string
	}{
		{"module too big", 0x100, 1, 0, 0, KindQuest, "module"},
		{"chapter too big", 0x70, 0x100, 0, 0, KindQuest, "chapter"},
		{"owner too big", 0x70, 1, 0x10000, 0, KindQuest, "owner"},
		{"index too big", 0x70, 1, 0, 0x10000, KindQuest, "index"},
		{"negative", 0x70, -1, 0, 0, KindQuest, "chapter"},
		{"unknown kind", 0x70, 1, 0, 0, "flurb", "unknown object type"},
	}
	for _, c := range cases {
		_, err := QID(c.module, c.chapter, c.kind, c.owner, c.index)
		if err == nil || !strings.Contains(err.Error(), c.wantIn) {
			t.Errorf("%s: QID err = %v, want it to contain %q", c.name, err, c.wantIn)
		}
	}
}

func TestToLongPinnedVectors(t *testing.T) {
	cases := []struct {
		hex  string
		want int64
	}{
		// qid.py docstring: to_long("7B00000600000001")
		{"7B00000600000001", 8863084092434939905},
		{"7B01020300050000", 8863367753550331904},
		{"7B70000600000001", 8894609289826533377},
		{"7B0000070001000E", 8863084096729972750},
		// high-bit ids wrap to negative — never minted by this package,
		// but to_long mirrors the Python arithmetic exactly:
		{"8B00000600000001", -8430738476667764735},
		{"FFFFFFFFFFFFFFFF", -1},
	}
	for _, c := range cases {
		got, err := ToLong(c.hex)
		if err != nil {
			t.Fatalf("ToLong(%s): %v", c.hex, err)
		}
		if got != c.want {
			t.Errorf("ToLong(%s) = %d, want %d", c.hex, got, c.want)
		}
	}
	if _, err := ToLong("short"); err == nil {
		t.Error("ToLong(short): expected an error")
	}
}

func TestParsePinnedVectors(t *testing.T) {
	parts, err := Parse("7B22010300010000")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := Parts{Module: 34, Chapter: 1, Type: KindQuest, Owner: 1, Index: 0, Long: 8872655328269893632}
	if parts != want {
		t.Errorf("Parse = %+v, want %+v", parts, want)
	}
	parts, err = Parse("7B0000070001000E")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parts.Type != KindTableEntry || parts.Owner != 1 || parts.Index != 14 {
		t.Errorf("Parse table entry = %+v", parts)
	}
	for _, bad := range []string{"1A1A1A1A1A1A1AA1", "deadbeefdeadbeef", "7b00000600000001", "7B0000060000000"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q): expected an error (not a library id)", bad)
		}
	}
}

func TestLibraryPredicates(t *testing.T) {
	// qid.py output: is_library_id / is_valid_id on the same inputs.
	if !IsLibraryID("7B00000600000001") || !IsValidID("7B00000600000001") {
		t.Error("7B00000600000001 should be a valid library id")
	}
	if IsLibraryID("1A1A1A1A1A1A1AA1") || !IsValidID("1A1A1A1A1A1A1AA1") {
		t.Error("1A1A1A1A1A1A1AA1 is valid hex but not a library id")
	}
	if IsValidID("deadbeefdeadbeef") || IsValidID("7b00000600000001") || IsValidID("7B0000060000000") {
		t.Error("lowercase / short ids must not count as valid (uppercase-only, as in qid.py)")
	}
	if !IsLoadable("7B00000600000001") || IsLoadable("8B00000600000001") {
		t.Error("IsLoadable should follow the first-digit ≤ 7 rule (fuqids.is_loadable)")
	}
}

func TestParseModule(t *testing.T) {
	for text, want := range map[string]int{"0x70": 112, "112": 112, "0x7f": 127, "0": 0, "255": 255} {
		got, err := ParseModule(text)
		if err != nil || got != want {
			t.Errorf("ParseModule(%q) = %d, %v; want %d", text, got, err, want)
		}
	}
	for _, text := range []string{"70h", "-1", "256", "abc", ""} {
		if _, err := ParseModule(text); err == nil {
			t.Errorf("ParseModule(%q): expected an error", text)
		}
	}
}

// TestChapterRemapPinnedVectors pins the conservative renumbering port
// (fuqids.chapter_remap) against the same trees the Python produced these
// results for (2026-12-10).
func TestChapterRemapPinnedVectors(t *testing.T) {
	t.Run("conservative keep", func(t *testing.T) {
		doc := compound(t, `{
			id: "7B70010200000001"
			group: "7B70000100000001"
			quests: [
				{
					tasks: [{ type: "checkmark" }]
				}
				{
					id: "7B70010300020000"
					tasks: [{ id: "7B70010400020001" type: "checkmark" }]
					rewards: [{ id: "7B7001050002000B" type: "xp" xp: 10 }]
				}
				{
					tasks: [{ type: "checkmark" }]
				}
			]
		}`)
		remap, err := ChapterRemap(doc, 0x70, 1)
		if err != nil {
			t.Fatalf("ChapterRemap: %v", err)
		}
		assertRemap(t, remap, [][2]string{
			{"7B70000100000001", "7B70000100000001"},
			{"7B70010200000001", "7B70010200000001"},
			{"7B70010300020000", "7B70010300020000"},
			{"7B70010400020001", "7B70010400020001"},
			{"7B7001050002000B", "7B7001050002000B"},
		})
	})

	t.Run("full renumber", func(t *testing.T) {
		doc := compound(t, `{
			id: "1A1A1A1A1A1A1AA1"
			group: "1B1B1B1B1B1B1BB1"
			quests: [
				{
					id: "2A2A2A2A2A2A2AA1"
					tasks: [{ id: "3A2A2A2A2A2A2AA1" type: "item" item: { id: "x:y" } }]
					rewards: [
						{ id: "4A2A2A2A2A2A2AA1" type: "xp" xp: 5 }
						{ id: "4A2A2A2A2A2A2AA2" type: "xp" xp: 6 }
					]
				}
				{
					id: "2A2A2A2A2A2A2AA2"
					tasks: [{ id: "3A2A2A2A2A2A2AA2" type: "checkmark" }]
				}
			]
		}`)
		remap, err := ChapterRemap(doc, 0x70, 1)
		if err != nil {
			t.Fatalf("ChapterRemap: %v", err)
		}
		assertRemap(t, remap, [][2]string{
			{"1A1A1A1A1A1A1AA1", "7B70010200000001"},
			{"1B1B1B1B1B1B1BB1", "7B70000100000001"},
			{"2A2A2A2A2A2A2AA1", "7B70010300010000"},
			{"2A2A2A2A2A2A2AA2", "7B70010300020000"},
			{"3A2A2A2A2A2A2AA1", "7B70010400010001"},
			{"3A2A2A2A2A2A2AA2", "7B70010400020001"},
			{"4A2A2A2A2A2A2AA1", "7B7001050001000B"},
			{"4A2A2A2A2A2A2AA2", "7B7001050001000C"},
		})
	})

	t.Run("fresh tree without ids", func(t *testing.T) {
		// Python: chapter_remap on a tree with no ids returns {} — the
		// caller writes the computed ids; the owner allocation still runs.
		doc := compound(t, `{
			quests: [
				{ tasks: [{ type: "checkmark" }], rewards: [{ type: "xp" xp: 10 }] }
				{ tasks: [{ type: "checkmark" }], rewards: [{ type: "xp" xp: 20 }] }
			]
		}`)
		remap, err := ChapterRemap(doc, 0x70, 1)
		if err != nil {
			t.Fatalf("ChapterRemap: %v", err)
		}
		if len(remap) != 0 {
			t.Fatalf("expected an empty remap, got %v", remap)
		}
	})

	t.Run("id used in two slots errors", func(t *testing.T) {
		// Python: SystemExit "id … used in two slots (…' then '…' for quest)"
		doc := compound(t, `{
			quests: [
				{ id: "7B70010300010000" tasks: [] }
				{ id: "7B70010300010000" tasks: [] }
			]
		}`)
		_, err := ChapterRemap(doc, 0x70, 1)
		if err == nil || !strings.Contains(err.Error(), "used in two slots") {
			t.Fatalf("expected a two-slots error, got %v", err)
		}
	})
}

// TestRemapTreePinned: fuqids.remap_tree substitutes every matching string
// scalar, in place, in document order.
func TestRemapTreePinned(t *testing.T) {
	doc := compound(t, `{
		id: "1A1A1A1A1A1A1AA1"
		group: "1B1B1B1B1B1B1BB1"
		quests: [
			{
				id: "2A2A2A2A2A2A2AA1"
				dependencies: ["2A2A2A2A2A2A2AA2"]
				tasks: [{ id: "3A2A2A2A2A2A2AA1" type: "item" item: { id: "x:y" } }]
			}
		]
	}`)
	remap := map[string]string{
		"1A1A1A1A1A1A1AA1": "7B70010200000001",
		"2A2A2A2A2A2A2AA1": "7B70010300010000",
		"2A2A2A2A2A2A2AA2": "7B70010300020000",
		"3A2A2A2A2A2A2AA1": "7B70010400010001",
		"1B1B1B1B1B1B1BB1": "7B70000100000001",
	}
	RemapTree(doc, remap)
	if got := text(doc, "id"); got != "7B70010200000001" {
		t.Errorf("chapter id after remap: %s", got)
	}
	if got := text(doc, "group"); got != "7B70000100000001" {
		t.Errorf("group after remap: %s", got)
	}
	q := compounds(doc, "quests")[0]
	if got := text(q, "id"); got != "7B70010300010000" {
		t.Errorf("quest id after remap: %s", got)
	}
	// item id "x:y" is not an object id and must be untouched
	task := compounds(q, "tasks")[0]
	itemV, ok := task.Get("item")
	if !ok {
		t.Fatal("item field lost")
	}
	if got := text(itemV.(*snbt.Compound), "id"); got != "x:y" {
		t.Errorf("item id after remap: %s (must stay untouched)", got)
	}
}

func compound(t *testing.T, text string) *snbt.Compound {
	t.Helper()
	f, err := snbt.Parse([]byte(text))
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	doc, ok := f.Root.(*snbt.Compound)
	if !ok {
		t.Fatalf("fixture root is not a compound")
	}
	return doc
}

func assertRemap(t *testing.T, got map[string]string, want [][2]string) {
	t.Helper()
	have := sortedRemap(got)
	if len(have) != len(want) {
		t.Fatalf("remap size %d, want %d\n got: %v", len(have), len(want), have)
	}
	for i := range want {
		if have[i] != want[i] {
			t.Errorf("remap[%d] = %v, want %v", i, have[i], want[i])
		}
	}
}
