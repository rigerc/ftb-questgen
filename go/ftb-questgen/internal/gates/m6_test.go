package gates

import (
	"path/filepath"
	"strings"
	"testing"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/schema"
)

// mustLoad loads a book directory for a test.
func mustLoad(t *testing.T, dir string) *book.Book {
	t.Helper()
	b, err := book.Load(dir)
	if err != nil {
		t.Fatalf("book.Load(%s): %v", dir, err)
	}
	return b
}

// The r16 fixture, oracle-recorded (python3 snbt_lint.py books/defects/r16,
// 2026-12-10 — the oracle auto-discovers the fixture's own
// kubejs/server_scripts; the Go gate is given it via the --kubejs option):
//
//	WARN rewards.js: FTBQuestsKubeJSEvents.customReward does not exist —
//	     the event is FTBQuestsEvents.customReward (R16)
//	WARN shop.snbt: custom reward 4444444444444444 has no
//	     FTBQuestsEvents.customReward() handler in kubejs/server_scripts (R16)
//	WARN rewards.js: customReward handler targets 4545454545454545, which
//	     is not in the book (R16)                    <- oracle false positive
//
// The third finding names the custom reward 4545… that IS in the book and
// IS correctly bound: the oracle's collect_ids classifies every
// task/reward object task-like and drops its id from the handler-check's
// known set, so a correctly-bound custom reward can never pass there.
// That contradicts the rule's own docstring ("every handler id should
// exist in the book"), so the Go known set also carries the ids this rule
// collects (the m6.go divergence note). Both remaining findings match the
// oracle exactly.
func TestDefectFixtureR16KubeJS(t *testing.T) {
	opts := LintOptions{KubeJS: filepath.Join("../../testdata/books/defects/r16", "kubejs")}
	got := LintBookWith(loadFixture(t, "books/defects/r16"), opts)
	var r16 []string
	for _, f := range got {
		if f.Rule == R16 {
			r16 = append(r16, sig(f))
		}
	}
	want := []string{
		`R16|WARN|rewards.js|0|FTBQuestsKubeJSEvents.customReward does not exist — the event is FTBQuestsEvents.customReward|`,
		`R16|WARN|shop.snbt|0|custom reward 4444444444444444 has no FTBQuestsEvents.customReward() handler in kubejs/server_scripts|4444444444444444`,
	}
	if strings.Join(want, "\n") != strings.Join(r16, "\n") {
		t.Fatalf("R16 findings differ\n want:\n  %s\ngot:\n  %s",
			strings.Join(want, "\n  "), strings.Join(r16, "\n  "))
	}
}

// TestR16WithoutKubeJSOption: without --kubejs (or pointing at a directory
// without server_scripts/), every custom reward warns "cannot fire" — the
// oracle's no-kubejs/server_scripts state, verbatim.
func TestR16WithoutKubeJSOption(t *testing.T) {
	book := loadFixture(t, "books/defects/r16")
	for name, opts := range map[string]LintOptions{
		"no option":       {},
		"missing subdir":  {KubeJS: filepath.Join("../../testdata/books/defects/r16", "kubejs-missing")},
		"empty kubejsdir": {KubeJS: filepath.Join("../../testdata/books/defects/r16", "kubejs-nonexistent")},
	} {
		t.Run(name, func(t *testing.T) {
			got := LintBookWith(book, opts)
			var r16 []string
			for _, f := range got {
				if f.Rule == R16 {
					r16 = append(r16, sig(f))
				}
			}
			want := []string{
				`R16|WARN|shop.snbt|0|custom reward 4444444444444444 cannot fire — no kubejs/server_scripts found next to the book|4444444444444444`,
				`R16|WARN|shop.snbt|0|custom reward 4545454545454545 cannot fire — no kubejs/server_scripts found next to the book|4545454545454545`,
			}
			if strings.Join(want, "\n") != strings.Join(r16, "\n") {
				t.Fatalf("R16 findings differ\n want:\n  %s\ngot:\n  %s",
					strings.Join(want, "\n  "), strings.Join(r16, "\n  "))
			}
		})
	}
}

// TestR16HandlerTargetingUnknownID: a handler bound to an id that is
// neither an object, a chapter, nor a collected custom reward warns — the
// rule's "every handler id should exist in the book" half.
func TestR16HandlerTargetingUnknownID(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "chapters", "welcome.snbt"), `{
		filename: "welcome"
		group: "0000000000000000"
		id: "1B1B1B1B1B1B1B1B"
		order_index: 0
		quests: [
		]
	}`)
	write(t, filepath.Join(dir, "lang", "en_us.snbt"), `{
		chapter.1B1B1B1B1B1B1B1B.title: "Welcome"
	}`)
	write(t, filepath.Join(dir, "kubejs", "server_scripts", "handlers.js"),
		"FTBQuestsEvents.customReward('A2A2A2A2A2A2A2A2', event => {})\n")

	got := LintBookWith(mustLoad(t, dir), LintOptions{KubeJS: filepath.Join(dir, "kubejs")})
	var r16 []string
	for _, f := range got {
		if f.Rule == R16 {
			r16 = append(r16, sig(f))
		}
	}
	want := []string{
		`R16|WARN|handlers.js|0|customReward handler targets A2A2A2A2A2A2A2A2, which is not in the book|A2A2A2A2A2A2A2A2`,
	}
	if strings.Join(want, "\n") != strings.Join(r16, "\n") {
		t.Fatalf("R16 findings differ\n want:\n  %s\ngot:\n  %s",
			strings.Join(want, "\n  "), strings.Join(r16, "\n  "))
	}
}

// TestR20StageIsHard pins the settled, server-verified half of the M6
// acceptance: `stage` is HARD (FTB silently rewrites it to "custom" and
// the quest can never complete), `location` is WARN.
func TestR20StageIsHard(t *testing.T) {
	got := LintBook(loadFixture(t, "books/defects/r20"))
	stage, location := 0, 0
	for _, f := range got {
		if f.Rule != R20 {
			continue
		}
		switch {
		case f.Severity == Hard && strings.Contains(f.Message, `"stage"`):
			stage++
		case f.Severity == Warn && strings.Contains(f.Message, `"location"`):
			location++
		default:
			t.Errorf("unexpected R20 finding: %s", f.String())
		}
	}
	if stage != 1 || location != 1 {
		t.Fatalf("want 1 hard stage + 1 warn location, got %d + %d", stage, location)
	}
	// The stage finding is the only exit-blocking one without --strict.
	blocking := BlockingFindings(got, false)
	if len(blocking) != 1 || blocking[0].Rule != R20 || blocking[0].Severity != Hard {
		t.Fatalf("non-strict blocking set must be the stage finding alone: %s",
			strings.Join(sigs(blocking), "\n  "))
	}
}

// TestR20StageRewardIsLegal pins the documented task-scoping divergence
// from the oracle: the oracle's type_objects flags a `stage` REWARD too,
// but a stage reward is a documented type (testdata/references/
// tasks-and-rewards.md "Stage Reward") that the emitter legitimately
// writes, and the FUQ validate.py origin (the rule's source of truth)
// checks quest.tasks only. Go is task-scoped; the oracle over-reaches.
func TestR20StageRewardIsLegal(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "chapters", "stages.snbt"), `{
		filename: "stages"
		group: "0000000000000000"
		id: "1B1B1B1B1B1B1B1B"
		order_index: 0
		quests: [
			{
				id: "1C1C1C1C1C1C1C1C"
				rewards: [
					{
						add: true
						id: "3333333333333333"
						stage: "visited_nether"
						type: "stage"
					}
				]
				tasks: [
					{
						id: "1D1D1D1D1D1D1D1D"
						type: "checkmark"
					}
				]
				x: 0.0d
				y: 0.0d
			}
		]
	}`)
	write(t, filepath.Join(dir, "lang", "en_us.snbt"), `{
		chapter.1B1B1B1B1B1B1B1B.title: "Stages"
		quest.1C1C1C1C1C1C1C1C.title: "Stage reward"
	}`)
	for _, f := range LintBook(mustLoad(t, dir)) {
		if f.Rule == R20 {
			t.Errorf("a stage REWARD must not be flagged: %s", f.String())
		}
	}
}

// TestR18InlineStyleGroupTitle pins the documented style-awareness delta:
// an inline-style book keeps group titles in chapter_groups.snbt, and a
// titled inline group passes R18 where the oracle (style-blind) would
// flag it; a blank inline title still flags, with the inline message.
func TestR18InlineStyleGroupTitle(t *testing.T) {
	bookOf := func(t *testing.T, title string) string {
		t.Helper()
		dir := t.TempDir()
		groupEntry := `{ id: "1A1A1A1A1A1A1A1A" }`
		if title != "" {
			groupEntry = `{ id: "1A1A1A1A1A1A1A1A" title: "` + title + `" }`
		}
		write(t, filepath.Join(dir, "chapters", "welcome.snbt"), `{
			filename: "welcome"
			group: "1A1A1A1A1A1A1A1A"
			id: "1B1B1B1B1B1B1B1B"
			order_index: 0
			title: "Welcome"
			quests: [
			]
		}`)
		write(t, filepath.Join(dir, "chapter_groups.snbt"),
			"{\n\tchapter_groups: [\n\t\t"+groupEntry+"\n\t]\n}\n")
		return dir
	}

	t.Run("titled inline group passes", func(t *testing.T) {
		for _, f := range LintBook(mustLoad(t, bookOf(t, "EXAMPLE MOD"))) {
			if f.Rule == R18 {
				t.Errorf("inline-titled group must pass: %s", f.String())
			}
		}
	})
	t.Run("blank inline title flags", func(t *testing.T) {
		got := LintBook(mustLoad(t, bookOf(t, "&e&l")))
		var r18 []string
		for _, f := range got {
			if f.Rule == R18 {
				r18 = append(r18, sig(f))
			}
		}
		want := []string{
			`R18|hard|chapter_groups.snbt|0|group 1A1A1A1A1A1A1A1A has no title — the group header renders blank|1A1A1A1A1A1A1A1A`,
		}
		if strings.Join(want, "\n") != strings.Join(r18, "\n") {
			t.Fatalf("R18 findings differ\n want:\n  %s\ngot:\n  %s",
				strings.Join(want, "\n  "), strings.Join(r18, "\n  "))
		}
	})
}

// TestStrictPromotesWarns pins the --strict option semantics on the API:
// without strict only Hard findings block; with strict every finding
// blocks (the Python oracle's `hard = [f for f in findings if strict or
// not f.startswith("WARN ")]`). The findings themselves — including their
// severities — are unchanged by the option.
func TestStrictPromotesWarns(t *testing.T) {
	got := LintBook(loadFixture(t, "books/defects/r20")) // one hard + one warn
	nonStrict := BlockingFindings(got, false)
	strict := BlockingFindings(got, true)
	if len(nonStrict) == 0 || len(nonStrict) >= len(got) {
		t.Fatalf("non-strict blocking set must be the hard findings: %d of %d", len(nonStrict), len(got))
	}
	if len(strict) != len(got) {
		t.Fatalf("strict blocking set must be every finding: %d of %d", len(strict), len(got))
	}
	if strings.Join(sigs(strict), "\n") != strings.Join(sigs(got), "\n") {
		t.Fatalf("strict must not change the findings themselves")
	}
}

// TestRequiredFieldsPinnedToRegistry pins the R14 demanded-field sets to
// internal/schema's registry (the single source of truth — gates never
// re-declare the type table): every field requiredFields/requiredAny
// demands on a book exists as a registry field of a same-named type, and
// the registry covers exactly the oracle's KNOWN_TYPES (the flat 21-name
// set from snbt_lint.py, snapshot == canonical).
func TestRequiredFieldsPinnedToRegistry(t *testing.T) {
	registryFields := map[string]map[string]bool{}
	for _, typ := range schema.Tasks() {
		registryFields[typ.Name] = map[string]bool{}
		for _, f := range typ.Fields {
			registryFields[typ.Name][f.Name] = true
		}
	}
	for _, typ := range schema.Rewards() {
		if registryFields[typ.Name] == nil {
			registryFields[typ.Name] = map[string]bool{}
		}
		for _, f := range typ.Fields {
			registryFields[typ.Name][f.Name] = true
		}
	}
	for _, typ := range []string{
		"item", "kill", "advancement", "dimension", "stat", "biome",
		"structure", "stage", "fluid", "energy", "xp", "xp_levels", "command",
	} {
		for _, f := range requiredFields(typ) {
			if !registryFields[typ][f] {
				t.Errorf("required field %q of type %q is not in the registry", f, typ)
			}
		}
	}
	for _, f := range requiredAny("location") {
		if !registryFields["location"][f] {
			t.Errorf("required-any field %q of location is not in the registry", f)
		}
	}

	// The oracle's KNOWN_TYPES (21 names; task and reward types share one
	// unprefixed namespace).
	oracleKnown := []string{
		"item", "checkmark", "kill", "location", "advancement", "dimension",
		"stat", "biome", "structure", "stage", "fluid", "energy",
		"xp", "xp_levels", "command", "choice", "all_table", "random",
		"loot", "toast", "custom",
	}
	got := knownTypes()
	if len(got) != len(oracleKnown) {
		t.Fatalf("registry name set = %d names, oracle KNOWN_TYPES = %d", len(got), len(oracleKnown))
	}
	for _, name := range oracleKnown {
		if !got[name] {
			t.Errorf("registry is missing type %q", name)
		}
	}
}
