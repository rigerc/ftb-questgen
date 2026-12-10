package gates

import (
	"strings"
	"testing"
)

// One fixture book per rule under testdata/books/defects/<rule>/ (PLAN.md
// §10 negative fixtures, including the pack-b defect shapes: high-bit id,
// templating residue, dangling table_id). Every fixture was run through the
// Python oracle first; each table below records what the oracle printed so
// the Go expectation stays traceable to it.
//
// Oracle runs on 2026-12-10 (python3 skill/scripts/snbt_lint.py <fixture>):
//
//	r1:  R4 + R1(object) + R1(task)                      — identical here
//	r2:  R2                                              — identical here
//	r3:  R3 blank x2                                     — identical here
//	r4:  R4 filename mismatch                            — identical here
//	r5:  R5 + R14 unknown (the namespaced value is also an
//	      unknown type, prefixed.snbt:12)                 — identical here
//	r6:  (nothing — the Python chapter-stem graph cannot
//	      see a quest-level cycle; see lintCycles)       — Go finds the cycle
//	r7:  R7 at comma.snbt:13 (the `}],` line carries a
//	      bracket, so the regex skips it; Go agrees)     — identical here
//	r8:  R8 x2 + R19 warn (mystery_crate.snbt is
//	      crate-named without a rarity word)             — identical here
//	r9:  R3 warn + R8 malformed + R9 x2                  — identical here
//	r10: R10 warn + R13 hard                             — identical here
//	r11: R11 + R18 (the fixture's group 1A1A… has no
//	      chapter_group.<id>.title)                       — identical here
//	r13: R13 x2, with line numbers, + R19 warn
//	      (reward_tables/badcrate.snbt is crate-named)    — identical here;
//	      the r13 book also carries a reward_tables/ file
//	      whose high-bit table id Go flags and the
//	      oracle cannot (R13 scans chapters + lang
//	      only there) — Go-beyond-oracle, per §6.13
//
// The r14–r20 books are the M6 fixtures, oracle-recorded the same way
// (canonical oracle; the snapshot and canonical copies of snbt_lint.py are
// identical for R14–R19):
//
//	r14: R14 hard x3 (xp, command, kill) + R14 unknown
//	      warn (mystic_transmute)                        — identical here
//	r15: R15 hard x3 + R15 unknown-key warn              — identical here
//	r16: R16 warn x2 (wrong event name; unbound 4444…)
//	      + a third oracle finding Go deliberately
//	      omits — see TestDefectFixtureR16KubeJS         — divergence, pinned
//	r17: R17 warn (&z; the `& ` before whitespace is the
//	      unsettled §1.7 candidate, flagged by neither)  — identical here
//	r18: R18 hard (group 1A1A… untitled; the 0000…
//	      default group is skipped)                      — identical here
//	r19: R19 warn (comon_crate; legendary_crate and
//	      plain_table pass)                              — identical here
//	r20: R20 hard (stage) + R20 warn (location)          — identical here
//
// Message text mirrors the oracle's wording; string values render with Go
// %q (double quotes) where Python's !r uses single quotes — cosmetic only,
// rule/severity/subject/file/line must match exactly.
func TestDefectFixtures(t *testing.T) {
	cases := []struct {
		rule string
		want []string
	}{
		{"r1", []string{
			`R4|hard|bad_id.snbt|0|chapter id "1b1b1b1b1b1b1b1b" is not 16 uppercase hex|1b1b1b1b1b1b1b1b`,
			`R1|hard|bad_id.snbt|0|invalid object id "1b1b1b1b1b1b1b1b"|1b1b1b1b1b1b1b1b`,
			`R1|hard|bad_id.snbt|0|invalid task/reward id "1234"|1234`,
		}},
		{"r2", []string{
			`R2|hard|lonely.snbt|0|dependency 1D1D1D1D1D1D1D1D target not found in book|1D1D1D1D1D1D1D1D`,
		}},
		{"r3", []string{
			`R3|hard|lang|0|chapter.1B1B1B1B1B1B1B1B.title is blank once color codes are stripped ("&e&l")|1B1B1B1B1B1B1B1B`,
			`R3|hard|lang|0|quest.1C1C1C1C1C1C1C1C.title is blank once color codes are stripped ("")|1C1C1C1C1C1C1C1C`,
		}},
		{"r4", []string{
			`R4|hard|welcome.snbt|0|filename "other_name" != "welcome"|`,
		}},
		{"r5", []string{
			`R5|hard|prefixed.snbt|0|namespaced task/reward type "ftbquests:item"|`,
			`R14|WARN|prefixed.snbt|12|unknown task/reward type "ftbquests:item" — mods may register their own|`,
		}},
		{"r6", []string{
			`R6|hard||0|dependency cycle: 1C1C1C1C1C1C1C1C -> 1D1D1D1D1D1D1D1D -> 1C1C1C1C1C1C1C1C|1C1C1C1C1C1C1C1C,1D1D1D1D1D1D1D1D`,
		}},
		{"r7", []string{
			`R7|hard|comma.snbt|13|trailing comma on a field line|`,
		}},
		{"r8", []string{
			`R8|hard|dangling.snbt|0|table_id 2492709722703021786 has no matching reward_tables/ entry|`,
			`R8|hard|dangling.snbt|0|reward_table "missing_table" has no matching reward_tables/ entry|missing_table`,
			`R19|WARN|reward_tables/mystery_crate.snbt|0|crate-named table without a rarity preset word (common/uncommon/rare/epic/legendary) — no auto loot-crate styling|`,
		}},
		{"r9", []string{
			`R3|WARN|lang|0|missing quest.1C1C1C1C1C1C1C1C.title|1C1C1C1C1C1C1C1C`,
			`R8|hard|residue.snbt|0|malformed table_id "__R7__786L" — must be a decimal long|`,
			`R9|hard|residue.snbt|11|id-templating residue __R7__|`,
			`R9|hard|lang/en_us.snbt|3|id-templating residue __R2__|`,
		}},
		{"r10", []string{
			`R10|WARN|lang|0|quest.8D42D68BBF7B1109 matches no object in the book|8D42D68BBF7B1109`,
			`R13|hard|lang/en_us.snbt|4|id 8D42D68BBF7B1109 is >= 2^63 — FTB Quests will discard and regenerate it on load|8D42D68BBF7B1109`,
		}},
		{"r11", []string{
			`R11|hard|stray_group.snbt|0|group 1F1F1F1F1F1F1F1F is not in chapter_groups.snbt|1F1F1F1F1F1F1F1F`,
			`R18|hard|chapter_groups.snbt|0|group 1A1A1A1A1A1A1A1A has no chapter_group.1A1A1A1A1A1A1A1A.title in lang — the group header renders blank|1A1A1A1A1A1A1A1A`,
		}},
		{"r13", []string{
			`R13|hard|highbit.snbt|4|id 93DF3A1D114E8021 is >= 2^63 — FTB Quests will discard and regenerate it on load|93DF3A1D114E8021`,
			`R13|hard|lang/en_us.snbt|2|id 93DF3A1D114E8021 is >= 2^63 — FTB Quests will discard and regenerate it on load|93DF3A1D114E8021`,
			// The reward_tables finding is Go-beyond-oracle: Python's R13
			// scans chapters + lang only (its `texts` map has no table
			// files), so the oracle misses a high-bit TABLE id. Recorded
			// here per PLAN §6.13 — a bad table id takes every table_id
			// ref with it on load.
			`R13|hard|reward_tables/badcrate.snbt|2|id D4D4D4D4D4D4D4D4 is >= 2^63 — FTB Quests will discard and regenerate it on load|D4D4D4D4D4D4D4D4`,
			`R19|WARN|reward_tables/badcrate.snbt|0|crate-named table without a rarity preset word (common/uncommon/rare/epic/legendary) — no auto loot-crate styling|`,
		}},
		{"r14", []string{
			`R14|hard|types.snbt|12|task/reward type "xp" is missing required field(s): xp|`,
			`R14|hard|types.snbt|16|task/reward type "command" is missing required field(s): command|`,
			`R14|WARN|types.snbt|20|unknown task/reward type "mystic_transmute" — mods may register their own|`,
			`R14|hard|types.snbt|26|task/reward type "kill" is missing required field(s): entity|`,
		}},
		{"r15", []string{
			`R15|hard|data.snbt|3|default_reward_team must be true/false, got "yes"|`,
			`R15|hard|data.snbt|4|grid_scale must be numeric, got "big"|`,
			`R15|hard|data.snbt|5|progression_mode "fastest" is not one of ["flexible", "linear"]|`,
			`R15|WARN|data.snbt|6|unknown key "defualt_pause_game" — a typo silently uses the default at load|`,
		}},
		// r16 needs the --kubejs option; see TestDefectFixtureR16KubeJS.
		{"r17", []string{
			`R17|WARN|lang/*.snbt|2|invalid color code &z — renders literally in the tooltip|`,
		}},
		{"r18", []string{
			`R18|hard|chapter_groups.snbt|0|group 1A1A1A1A1A1A1A1A has no chapter_group.1A1A1A1A1A1A1A1A.title in lang — the group header renders blank|1A1A1A1A1A1A1A1A`,
		}},
		{"r19", []string{
			`R19|WARN|reward_tables/comon_crate.snbt|0|crate-named table without a rarity preset word (common/uncommon/rare/epic/legendary) — no auto loot-crate styling|`,
		}},
		{"r20", []string{
			`R20|hard|machines.snbt|13|task type "stage" — FTB silently rewrites it to "custom" and the quest can never be completed|`,
			`R20|WARN|machines.snbt|20|task type "location" pins the quest to fixed coordinates in one world|`,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.rule, func(t *testing.T) {
			got := LintBook(loadFixture(t, "books/defects/"+tc.rule))
			assertSigs(t, tc.want, got)
		})
	}
}

// TestHighBitIDIsHard is the M2 acceptance: a high-bit id is a HARD finding
// (it silently regenerates on load), not a warning. The r13 fixture also
// carries an R19 warn (badcrate.snbt — oracle-identical); the invariant
// here is that every R13 finding is hard.
func TestHighBitIDIsHard(t *testing.T) {
	got := LintBook(loadFixture(t, "books/defects/r13"))
	var r13 []Finding
	for _, f := range got {
		if f.Rule == R13 {
			r13 = append(r13, f)
		}
	}
	if len(r13) == 0 {
		t.Fatalf("no R13 findings: %s", strings.Join(sigs(got), "\n  "))
	}
	for _, f := range r13 {
		if f.Severity != Hard {
			t.Errorf("R13 finding must be hard: %s", f.String())
		}
	}
}
