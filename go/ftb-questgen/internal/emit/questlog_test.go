package emit

// Questlog emission tests (QUESTLOG-PLAN.md §6 Q3/Q4). The existing FTB
// tests are the non-regression half; these pin the new target: golden trees,
// byte-stable reruns, a round-trip fixed point, dependency lowering, and the
// QL4 hard errors (cycles, dangling refs, case collisions).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ftb-questgen/internal/spec"
)

// TestQuestlogGolden builds the committed questlog fixtures and compares the
// whole staging tree to testdata/questlog/<name>. Regenerate with:
//
//	go test ./internal/emit -run TestQuestlogGolden -update
func TestQuestlogGolden(t *testing.T) {
	for _, name := range []string{"valid", "nested"} {
		t.Run(name, func(t *testing.T) {
			sp := questlogSpec(t, name+".json")
			golden, err := filepath.Abs(filepath.Join("..", "..", "testdata", "questlog", name))
			if err != nil {
				t.Fatal(err)
			}
			if *update {
				if err := os.RemoveAll(golden); err != nil {
					t.Fatalf("clear golden: %v", err)
				}
				if _, err := BuildQuestlog(sp, QuestlogOptions{Dir: golden}); err != nil {
					t.Fatalf("rebuild golden: %v", err)
				}
			}
			fresh := t.TempDir()
			if _, err := BuildQuestlog(sp, QuestlogOptions{Dir: fresh}); err != nil {
				t.Fatalf("build: %v", err)
			}
			assertSameTree(t, fresh, golden)
		})
	}
}

// TestQuestlogDeterministic: two builds of the same spec are byte-identical.
func TestQuestlogDeterministic(t *testing.T) {
	sp := questlogSpec(t, "valid.json")
	a, b := t.TempDir(), t.TempDir()
	if _, err := BuildQuestlog(sp, QuestlogOptions{Dir: a}); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildQuestlog(sp, QuestlogOptions{Dir: b}); err != nil {
		t.Fatal(err)
	}
	assertSameTree(t, a, b)
}

// TestQuestlogRoundTrip pins the rule-5 analog: every emitted file parsed
// back with the stdlib decoder and re-rendered is byte-identical, i.e. the
// writer is a fixed point over its own output.
func TestQuestlogRoundTrip(t *testing.T) {
	for _, name := range []string{"valid", "nested"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := BuildQuestlog(questlogSpec(t, name+".json"), QuestlogOptions{Dir: dir}); err != nil {
				t.Fatal(err)
			}
			tree, err := walkTree(t, dir)
			if err != nil {
				t.Fatal(err)
			}
			for rel, data := range tree {
				if !json.Valid(data) {
					t.Fatalf("%s is not valid JSON", rel)
				}
				again, err := canonicalJSON(data)
				if err != nil {
					t.Fatalf("%s: canonicalJSON: %v", rel, err)
				}
				if string(again) != string(data) {
					t.Errorf("%s is not canonical:\n--- emitted\n%s\n--- re-rendered\n%s", rel, data, again)
				}
				if !strings.HasSuffix(string(data), "\n") {
					t.Errorf("%s does not end with LF", rel)
				}
			}
		})
	}
}

// TestQuestlogFieldOrder pins the documented top-level order and the
// chapter/quest id relationship.
func TestQuestlogFieldOrder(t *testing.T) {
	dir := t.TempDir()
	if _, err := BuildQuestlog(questlogSpec(t, "valid.json"), QuestlogOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	data := readEmitted(t, dir, "quests", "create", "cogwheels.json")
	if !strings.HasPrefix(string(data), "{\n  \"title\": ") {
		t.Errorf("quest file does not start with title:\n%s", data)
	}
	// title before description before objectives before rewards before
	// sort_order before icon before chapter (the reference document's order).
	order := []string{`"title"`, `"description"`, `"objectives"`, `"rewards"`, `"sort_order"`, `"icon"`, `"chapter"`}
	last := -1
	for _, key := range order {
		i := strings.Index(string(data), key)
		if i < 0 {
			t.Fatalf("missing %s in:\n%s", key, data)
		}
		if i < last {
			t.Errorf("%s is out of documented order in:\n%s", key, data)
		}
		last = i
	}
	if !strings.Contains(string(data), `"chapter": "questlog:create"`) {
		t.Errorf("chapter field missing: %s", data)
	}
}

// TestQuestlogDependencyLowering: spec dependencies become successor-side
// quest_complete requirements with full ids (QL4), and the old
// `dependencies` key is never emitted.
func TestQuestlogDependencyLowering(t *testing.T) {
	dir := t.TempDir()
	if _, err := BuildQuestlog(questlogSpec(t, "valid.json"), QuestlogOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	data := readEmitted(t, dir, "quests", "create", "water_wheel.json")
	if strings.Contains(string(data), `"dependencies"`) {
		t.Errorf("emitted file still carries spec-only dependencies:\n%s", data)
	}
	var doc struct {
		Requirements []struct {
			Type  string `json:"type"`
			Quest string `json:"quest"`
		} `json:"requirements"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Requirements) != 1 {
		t.Fatalf("requirements = %+v", doc.Requirements)
	}
	got := doc.Requirements[0]
	if got.Type != "questlog:quest_complete" || got.Quest != "questlog:create/cogwheels" {
		t.Errorf("requirement = %+v, want questlog:quest_complete -> questlog:create/cogwheels", got)
	}
}

// TestQuestlogTitleTemplating mirrors the FTB prose rule: authored title,
// else the first item objective's item name, else the prettified spec id.
func TestQuestlogTitleTemplating(t *testing.T) {
	doc := `{
		"target": "questlog",
		"chapters": [{"filename": "a", "quests": [
			{"id": "ore_sample", "objectives": [{"type": "questlog:item_obtain", "item": "minecraft:raw_iron"}]},
			{"id": "object_form", "objectives": [{"type": "questlog:item_craft", "item": {"id": "minecraft:diamond", "count": 2}}]},
			{"id": "no_item", "objectives": [{"type": "questlog:read"}]},
			{"id": "lore", "title": "Authored", "objectives": [{"type": "questlog:item_obtain", "item": "minecraft:apple"}]}
		]}]
	}`
	sp := mustDecodeQuestlog(t, doc)
	dir := t.TempDir()
	if _, err := BuildQuestlog(sp, QuestlogOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"ore_sample.json":  "Raw Iron",
		"object_form.json": "Diamond",
		"no_item.json":     "No Item",
		"lore.json":        "Authored",
	}
	for file, title := range want {
		data := readEmitted(t, dir, "quests", "a", file)
		var got struct {
			Title string `json:"title"`
		}
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if got.Title != title {
			t.Errorf("%s title = %q, want %q", file, got.Title, title)
		}
	}
}

// TestQuestlogSortOrder: authored sort_order, then the legacy order alias,
// then chapter Number × 1000 + 0-based position.
func TestQuestlogSortOrder(t *testing.T) {
	doc := `{
		"target": "questlog",
		"chapters": [{"filename": "a", "number": 3, "quests": [
			{"id": "first", "objectives": [{"type": "questlog:read"}]},
			{"id": "second", "sort_order": 7, "objectives": [{"type": "questlog:read"}]},
			{"id": "third", "order": 9, "objectives": [{"type": "questlog:read"}]}
		]}]
	}`
	sp := mustDecodeQuestlog(t, doc)
	dir := t.TempDir()
	if _, err := BuildQuestlog(sp, QuestlogOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{
		"first.json":  3000,
		"second.json": 7,
		"third.json":  9,
	}
	for file, order := range want {
		data := readEmitted(t, dir, "quests", "a", file)
		var got struct {
			SortOrder int `json:"sort_order"`
		}
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if got.SortOrder != order {
			t.Errorf("%s sort_order = %d, want %d", file, got.SortOrder, order)
		}
	}
}

// TestQuestlogCycleIsHard: an unwinnable cycle fails the build and names both
// quests (cross-chapter, proving the lowered ids, not spec-local names).
func TestQuestlogCycleIsHard(t *testing.T) {
	sp := questlogSpec(t, "cycle.json")
	_, err := BuildQuestlog(sp, QuestlogOptions{Dir: t.TempDir()})
	if err == nil {
		t.Fatal("cycle accepted")
	}
	for _, want := range []string{"cycle", "questlog:alpha/one", "questlog:beta/two"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

// TestQuestlogDanglingIsHard: a dependency naming no quest fails and names
// the successor and the missing ref.
func TestQuestlogDanglingIsHard(t *testing.T) {
	sp := questlogSpec(t, "dangling.json")
	_, err := BuildQuestlog(sp, QuestlogOptions{Dir: t.TempDir()})
	if err == nil {
		t.Fatal("dangling dependency accepted")
	}
	for _, want := range []string{"questlog:create/start", `"ghost"`, "not a quest"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

// TestQuestlogCaseCollisionIsHard: the write plan is checked case-
// insensitively before anything reaches disk (AGENTS.md #4). Spec validation
// already keeps ids lowercase, so the check is exercised at its seam.
func TestQuestlogCaseCollisionIsHard(t *testing.T) {
	err := checkQuestlogCollisions([]string{
		"quests/create/Wheels.json",
		"quests/create/wheels.json",
	})
	if err == nil {
		t.Fatal("case-insensitive collision accepted")
	}
	for _, want := range []string{"Wheels.json", "wheels.json", "case"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

// TestQuestlogRejectsFTBTarget: one target per spec.
func TestQuestlogRejectsFTBTarget(t *testing.T) {
	sp, err := spec.Decode([]byte(`{
		"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "checkmark"}]}]}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := BuildQuestlog(sp, QuestlogOptions{Dir: t.TempDir()}); err == nil {
		t.Fatal("FTB spec passed to BuildQuestlog")
	}
}

// TestQuestlogRefusesNonEmptyOut: emit creates new trees only.
func TestQuestlogRefusesNonEmptyOut(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildQuestlog(questlogSpec(t, "valid.json"), QuestlogOptions{Dir: dir}); err == nil {
		t.Fatal("non-empty output directory accepted")
	}
}

// TestQuestlogNoHTMLEscaping: the canonical writer must not turn <, > or &
// into \u003c-style escapes.
func TestQuestlogNoHTMLEscaping(t *testing.T) {
	doc := `{
		"target": "questlog",
		"chapters": [{"filename": "a", "quests": [
			{"id": "q", "title": "A < B & C > D", "description": ["x & y"], "objectives": [{"type": "questlog:read"}]}
		]}]
	}`
	sp := mustDecodeQuestlog(t, doc)
	dir := t.TempDir()
	if _, err := BuildQuestlog(sp, QuestlogOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	data := string(readEmitted(t, dir, "quests", "a", "q.json"))
	if !strings.Contains(data, `A < B & C > D`) || !strings.Contains(data, `x & y`) {
		t.Errorf("text was escaped:\n%s", data)
	}
}

// --- helpers -------------------------------------------------------------

func questlogSpec(t *testing.T, name string) *spec.Spec {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "specs", "questlog", name))
	if err != nil {
		t.Fatalf("read questlog fixture %s: %v", name, err)
	}
	sp, err := spec.Decode(data)
	if err != nil {
		t.Fatalf("decode questlog fixture %s: %v", name, err)
	}
	return sp
}

func mustDecodeQuestlog(t *testing.T, doc string) *spec.Spec {
	t.Helper()
	sp, err := spec.Decode([]byte(doc))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if errs := spec.Validate(sp); len(errs) > 0 {
		t.Fatalf("validate: %v", errs)
	}
	return sp
}

func readEmitted(t *testing.T, dir string, parts ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{dir}, parts...)...))
	if err != nil {
		t.Fatalf("read emitted %v: %v", parts, err)
	}
	return data
}
