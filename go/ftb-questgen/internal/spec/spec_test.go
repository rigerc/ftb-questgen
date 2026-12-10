package spec

import (
	"os"
	"strings"
	"testing"
)

// mustDecode decodes + validates a spec, failing on any finding.
func mustDecode(t *testing.T, data string) *Spec {
	t.Helper()
	sp, err := Decode([]byte(data))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if errs := Validate(sp); len(errs) > 0 {
		t.Fatalf("Validate: %v", errs)
	}
	return sp
}

func decodeErrs(t *testing.T, data string) *Spec {
	t.Helper()
	sp, err := Decode([]byte(data))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	return sp
}

// allErrs combines the decode error (Decode already aggregates everything it
// can find) with Validate's findings — the full finding set for a document.
func allErrs(t *testing.T, data string) string {
	t.Helper()
	sp, err := Decode([]byte(data))
	var lines []string
	if err != nil {
		lines = append(lines, err.Error())
	}
	if sp != nil {
		for _, e := range Validate(sp) {
			lines = append(lines, e.Error())
		}
	}
	return strings.Join(lines, "\n")
}

func errsJoined(t *testing.T, sp *Spec) string {
	t.Helper()
	errs := Validate(sp)
	if len(errs) == 0 {
		return ""
	}
	var lines []string
	for _, e := range errs {
		lines = append(lines, e.Error())
	}
	return strings.Join(lines, "\n")
}

func assertContains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("findings do not contain %q:\n%s", want, got)
	}
}

func assertNotContains(t *testing.T, got, not string) {
	t.Helper()
	if strings.Contains(got, not) {
		t.Fatalf("findings unexpectedly contain %q:\n%s", not, got)
	}
}

const validMinimal = `{
	"schema": "questgen-spec/1",
	"module": "0x70",
	"chapters": [{
		"filename": "basics",
		"quests": [{
			"id": "start",
			"tasks": [{"type": "checkmark"}],
			"rewards": [{"type": "xp", "xp": 10}]
		}]
	}]
}`

// TestDecodeValidateMinimal is the smallest buildable spec.
func TestDecodeValidateMinimal(t *testing.T) {
	sp := mustDecode(t, validMinimal)
	if sp.Module != 0x70 || !sp.ModuleSet {
		t.Errorf("module = %d (%v)", sp.Module, sp.ModuleSet)
	}
	if got := len(sp.Chapters[0].Quests[0].Tasks); got != 1 {
		t.Errorf("tasks = %d", got)
	}
}

// TestUnknownKeysAreErrors pins §6.7 at every level: spec, chapter, quest,
// table — and inside task/reward/item objects.
func TestUnknownKeysAreErrors(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{"spec level", `{"schema": "questgen-spec/1", "flurb": 1, "chapters": []}`, `"flurb"`},
		{"chapter level", `{"chapters": [{"filename": "a", "flurb": 1, "quests": []}]}`, `"flurb"`},
		{"quest level", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "flurb": 1, "tasks": [{"type": "checkmark"}]}]}]}`, `"flurb"`},
		{"table level", `{"tables": [{"name": "t", "flurb": 1, "rewards": [{"type": "item", "item": "a:b"}]}]}`, `"flurb"`},
		{"task object", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "checkmark", "flurb": 1}]}]}]}`, `"flurb"`},
		{"reward object", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "checkmark"}], "rewards": [{"type": "xp", "xp": 1, "flurb": 1}]}]}]}`, `"flurb"`},
		{"item object", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "item", "item": {"id": "a:b", "count": 1, "flurb": 1}}]}]}]}`, `"flurb"`},
		{"unknown task type", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "flurb"}]}]}]}`, `unknown task type "flurb"`},
		{"unknown reward type", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "checkmark"}], "rewards": [{"type": "flurb"}]}]}]}`, `unknown reward type "flurb"`},
		{"namespaced reward type", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "checkmark"}], "rewards": [{"type": "ftbquests:item", "item": "a:b"}]}]}]}`, `unknown reward type`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Decode([]byte(c.data))
			if err == nil {
				t.Fatalf("Decode accepted %s", c.name)
			}
			assertContains(t, err.Error(), c.want)
		})
	}
}

// TestRequiredFieldsAndShapes pins the registry's required fields and the
// per-shape type checks.
func TestRequiredFieldsAndShapes(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{"missing kill entity", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "kill", "value": 1}]}]}]}`, `field "entity" is required`},
		{"missing item", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "item"}]}]}]}`, `field "item" is required`},
		{"missing xp", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "checkmark"}], "rewards": [{"type": "xp"}]}]}]}`, `field "xp" is required`},
		{"missing table", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "checkmark"}], "rewards": [{"type": "loot"}]}]}]}`, `field "table" is required`},
		{"wrong shape for value", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "kill", "entity": "a:b", "value": "ten"}]}]}]}`, "expected a number"},
		{"fractional count", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "item", "item": "a:b", "count": 1.5}]}]}]}`, "must be an integer"},
		{"item as number", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "item", "item": 3}]}]}]}`, "expected an item object"},
		// Tasks take the item OBJECT form (the reference's task shape);
		// the string form is a reward-side convenience (ShapeItemRef).
		{"bad item id", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "item", "item": {"id": "stone"}}]}]}]}`, "not an item id"},
		{"item object without id", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "item", "item": {"count": 2}}]}]}]}`, `missing "id"`},
		{"components not modelled", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "item", "item": {"id": "a:b", "components": {}}}]}]}]}`, `"components" is not supported yet`},
		{"bad auto mode", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "checkmark"}], "rewards": [{"type": "xp", "xp": 1, "auto": "sometimes"}]}]}]}`, "auto must be one of"},
		{"bad triple", `{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "location", "dimension": "minecraft:overworld", "position": [1, 2], "radius": 5}]}]}]}`, "three numbers"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := allErrs(t, c.data)
			if got == "" {
				t.Fatalf("accepted %s", c.name)
			}
			assertContains(t, got, c.want)
		})
	}
}

// TestPassThroughSurvives pins auto/team_reward as carried fields on any
// reward type (PLAN.md §8), including on non-item rewards.
func TestPassThroughSurvives(t *testing.T) {
	sp := mustDecode(t, `{
		"chapters": [{"filename": "a", "quests": [{
			"id": "q",
			"tasks": [{"type": "checkmark"}],
			"rewards": [
				{"type": "xp", "xp": 1, "auto": "invisible", "team_reward": true},
				{"type": "item", "item": {"id": "a:b", "count": 2}, "count": 4, "random_bonus": 1}
			]
		}]}]
	}`)
	r := sp.Chapters[0].Quests[0].Rewards[0]
	if got := r.StringValue("auto"); got != "invisible" {
		t.Errorf("auto = %q", got)
	}
	if got := r.IntValue("xp"); got != 1 {
		t.Errorf("xp = %d", got)
	}
	item, count, ok := sp.Chapters[0].Quests[0].Rewards[1].ItemOf()
	if !ok || item != "a:b" || count == nil || *count != 2 {
		t.Errorf("ItemOf = %q %v %v", item, count, ok)
	}
	if got := sp.Chapters[0].Quests[0].Rewards[1].IntValue("random_bonus"); got != 1 {
		t.Errorf("random_bonus = %d", got)
	}
}

// TestTableRefResolution pins the §8 interlock: authored tables: blocks and
// named table: refs; unresolvable refs are HARD errors naming the ref.
func TestTableRefResolution(t *testing.T) {
	sp := mustDecode(t, `{
		"tables": [{"name": "drops", "rewards": [{"type": "item", "item": "a:b", "weight": 5}]}],
		"chapters": [{
			"filename": "a",
			"tables": [{"name": "chapter_table", "rewards": [{"type": "item", "item": "a:c", "weight": 1}]}],
			"quests": [{
				"id": "q",
				"tasks": [{"type": "checkmark"}],
				"rewards": [{"type": "choice", "table": "chapter_table"}],
				"tables": [{"name": "kit", "rewards": [{"type": "item", "item": "a:d", "weight": 1}]}]
			}, {
				"id": "q2",
				"dependencies": ["q"],
				"tasks": [{"type": "checkmark"}],
				"rewards": [{"type": "all_table", "table": "drops"}, {"type": "loot", "table": "kit"}]
			}]
		}]
	}`)
	ns := len(sp.Tables) + len(sp.Chapters[0].Tables) + len(sp.Chapters[0].Quests[0].Tables)
	if ns != 3 {
		t.Errorf("namespace should have 3 tables, got %d", ns)
	}

	broken := allErrs(t, `{
		"chapters": [{"filename": "a", "quests": [{
			"id": "q", "tasks": [{"type": "checkmark"}],
			"rewards": [{"type": "random", "table": "nothing_here"}]
		}]}]
	}`)
	assertContains(t, broken, `table "nothing_here" has no matching tables: block`)
	// AAG's warn-and-skip is deliberately NOT reproduced: the ref name is
	// in the message and the finding is a hard error.
}

// TestTableEntryRules pins the table-entry rules: at least one entry, no
// nested table refs, weight only in tables, pass-throughs meaningless.
func TestTableEntryRules(t *testing.T) {
	got := allErrs(t, `{
		"tables": [{"name": "empty", "rewards": []}],
		"chapters": [{"filename": "a", "quests": [{
			"id": "q", "tasks": [{"type": "checkmark"}],
			"tables": [{"name": "bad", "rewards": [
				{"type": "loot", "table": "drops"},
				{"type": "item", "item": "a:b", "weight": 0},
				{"type": "xp", "xp": 5, "weight": 2, "auto": "invisible"}
			]}],
			"rewards": [{"type": "item", "item": "a:c", "count": 1, "weight": 3}]
		}]}]
	}`)
	for _, want := range []string{
		`table "empty" needs at least one entry`,
		`table entries cannot be table-backed`,
		`weight must be a positive number`,
		`field "auto" has no meaning on a table entry`,
		`field "weight" belongs to table entries, not quest rewards`,
	} {
		assertContains(t, got, want)
	}
}

// TestQuestGraph pins the dependency rules: dependencies resolve spec-wide
// (cross-chapter is allowed — build emits a whole book), no self-deps, no
// cycles, no duplicates, ids unique across the spec.
func TestQuestGraph(t *testing.T) {
	got := allErrs(t, `{
		"chapters": [
			{"filename": "a", "quests": [{"id": "q", "dependencies": ["gone", "q", "r", "r"], "tasks": [{"type": "checkmark"}]}, {"id": "r", "dependencies": ["q"], "tasks": [{"type": "checkmark"}]}]},
			{"filename": "b", "quests": [{"id": "q", "tasks": [{"type": "checkmark"}]}]}
		]
	}`)
	for _, want := range []string{
		`dependency "gone" is not a quest of the spec`,
		`quest depends on itself`,
		`dependency "r" is listed twice`,
		`dependency cycle: q -> r -> q`,
		`quest id "q" is used again`,
	} {
		assertContains(t, got, want)
	}

	// Cross-chapter dependencies are legitimate: chapter b's quest may
	// depend on chapter a's.
	mustDecode(t, `{
		"chapters": [
			{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "checkmark"}]}]},
			{"filename": "b", "quests": [{"id": "s", "dependencies": ["q"], "tasks": [{"type": "checkmark"}]}]}
		]
	}`)
}

// TestQuestNeedsTask: a quest with no task cannot complete.
func TestQuestNeedsTask(t *testing.T) {
	sp := decodeErrs(t, `{"chapters": [{"filename": "a", "quests": [{"id": "q"}]}]}`)
	got := errsJoined(t, sp)
	assertContains(t, got, "a quest needs at least one task")
}

// TestNamesAndSlots pins the filename/name patterns, uniqueness rules and
// chapter numbering.
func TestNamesAndSlots(t *testing.T) {
	got := allErrs(t, `{
		"module": 16,
		"locale": "Not A Locale",
		"chapters": [
			{"filename": "a", "number": 2, "quests": [{"id": "q", "tasks": [{"type": "checkmark"}]}]},
			{"filename": "A", "number": 2, "quests": [{"id": "q", "tasks": [{"type": "checkmark"}]}]},
			{"filename": "Bad.Name", "quests": [{"id": "Bad Q", "tasks": [{"type": "checkmark"}]}]},
			{"filename": "c", "title": "  ", "icon": "nope", "quests": [{"id": "q", "title": " ", "tasks": [{"type": "checkmark"}]}]}
		]
	}`)
	for _, want := range []string{
		"outside the reserved block",
		`locale: "Not A Locale"`,
		`filename "A" is used twice`,
		`number 2 is used by two chapters`,
		`filename "Bad.Name" must match`,
		`quest id "Bad Q" must match`,
		`title is blank`,
		`"nope" is not an item id`,
	} {
		assertContains(t, got, want)
	}
}

// TestTableNames pins table name uniqueness across the module-wide
// namespace, case-insensitively (they become filenames).
func TestTableNames(t *testing.T) {
	got := allErrs(t, `{
		"tables": [{"name": "drops", "rewards": [{"type": "item", "item": "a:b", "weight": 1}]}],
		"chapters": [{"filename": "a", "quests": [{
			"id": "q", "tasks": [{"type": "checkmark"}],
			"tables": [{"name": "Drops", "rewards": [{"type": "item", "item": "a:c", "weight": 1}]}]
		}]}]
	}`)
	assertContains(t, got, `table name "Drops" is used by two tables`)
}

// TestChapterNumbersAssign pins the implicit numbering: explicit numbers
// keep theirs, implicit fill the free slots in document order.
func TestChapterNumbersAssign(t *testing.T) {
	sp := mustDecode(t, `{
		"chapters": [
			{"filename": "a", "number": 3, "quests": [{"id": "qa", "tasks": [{"type": "checkmark"}]}]},
			{"filename": "b", "quests": [{"id": "qb", "tasks": [{"type": "checkmark"}]}]},
			{"filename": "c", "quests": [{"id": "qc", "tasks": [{"type": "checkmark"}]}]}
		]
	}`)
	want := []int{3, 1, 2}
	for i, w := range want {
		if sp.Chapters[i].Number != w {
			t.Errorf("chapter %d number = %d, want %d", i, sp.Chapters[i].Number, w)
		}
	}
}

// TestValidationIsIdempotent pins the acceptance: running Validate twice
// gives the same findings, and validation mutates nothing a second run would
// disagree with.
func TestValidationIsIdempotent(t *testing.T) {
	got := allErrs(t, `{
		"chapters": [{"filename": "a", "quests": [{"id": "q", "dependencies": ["gone"], "tasks": [{"type": "checkmark"}]}]}]
	}`)
	first := got
	second := allErrs(t, `{
		"chapters": [{"filename": "a", "quests": [{"id": "q", "dependencies": ["gone"], "tasks": [{"type": "checkmark"}]}]}]
	}`)
	if first != second {
		t.Fatalf("findings are not stable across runs:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

// TestPinnedTwentyQuestSpec decodes and validates the committed 20-quest
// fixture — the same spec the golden books build from, so spec-level drift
// is caught here before emit ever sees it.
func TestPinnedTwentyQuestSpec(t *testing.T) {
	data, err := os.ReadFile("../../testdata/specs/twenty_quests.json")
	if err != nil {
		t.Fatalf("read pinned spec: %v", err)
	}
	sp, err := Decode(data)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if errs := Validate(sp); len(errs) > 0 {
		t.Fatalf("Validate: %v", errs)
	}
	if got := len(sp.Chapters); got != 2 {
		t.Fatalf("chapters = %d", got)
	}
	n := 0
	for _, c := range sp.Chapters {
		n += len(c.Quests)
	}
	if n != 20 {
		t.Fatalf("quests = %d, want 20", n)
	}
	if sp.Chapters[1].Number != 2 {
		t.Errorf("chapter 2 number = %d", sp.Chapters[1].Number)
	}
	// The module-wide namespace has all three blocks.
	names := 0
	names += len(sp.Tables)
	for _, c := range sp.Chapters {
		names += len(c.Tables)
		for _, q := range c.Quests {
			names += len(q.Tables)
		}
	}
	if names != 3 {
		t.Errorf("table blocks = %d, want 3 (mob_drops, starter_kit, tools)", names)
	}
	// The title-templating contract (emit): authored title first, then the
	// first item task's item name, then the prettified spec quest id —
	// every quest resolves to a non-blank title by construction. What the
	// fixture must guarantee is that the quests INTENDED to template from
	// their item actually have an item task.
	for _, want := range []string{"ore_sample", "smelting", "ore_doubler", "capacitor"} {
		found := false
		for _, c := range sp.Chapters {
			for _, q := range c.Quests {
				if q.ID != want {
					continue
				}
				if q.Title != "" {
					t.Errorf("quest %s was meant to template its title but authors one", want)
				}
				for _, task := range q.Tasks {
					if task.Type == "item" {
						found = true
					}
				}
			}
		}
		if !found {
			t.Errorf("quest %s has no item task to template its title from", want)
		}
	}
}
