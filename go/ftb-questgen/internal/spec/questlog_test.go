package spec

// Questlog-target spec tests (QUESTLOG-PLAN.md §6 Q2). The FTB suite in
// spec_test.go is untouched: that is the primary acceptance — the dispatch
// must not move any FTB result. These tests pin the new half: the target
// marker, per-target vocabulary, the shape checks the decode layer owns,
// and the wrong-target rejection in both directions.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ftb-questgen/internal/schema"
)

func readQuestlogFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "specs", "questlog", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

// TestQuestlogSpecDecodesAndValidates: the committed valid questlog spec
// decodes into the one model and validates clean.
func TestQuestlogSpecDecodesAndValidates(t *testing.T) {
	sp := mustDecode(t, string(readQuestlogFixture(t, "valid.json")))
	if sp.Target != schema.TargetQuestlog {
		t.Fatalf("target = %q, want %q", sp.Target, schema.TargetQuestlog)
	}
	if got := len(sp.Chapters); got != 2 {
		t.Fatalf("chapters = %d, want 2", got)
	}
	q := sp.Chapters[0].Quests[0]
	if len(q.Objectives) != 1 || q.Objectives[0].Kind != schema.KindObjective {
		t.Fatalf("objectives = %+v", q.Objectives)
	}
	if q.Objectives[0].Type != "questlog:item_obtain" {
		t.Errorf("objective type = %q", q.Objectives[0].Type)
	}
	if len(q.Rewards) != 2 || q.Rewards[0].Kind != schema.KindReward {
		t.Fatalf("rewards = %+v", q.Rewards)
	}
	if !sp.Chapters[0].DefaultChapterSet || !sp.Chapters[0].DefaultChapter {
		t.Error("default_chapter did not survive decode")
	}
	second := sp.Chapters[0].Quests[1]
	if !second.IncludeInMainSet || !second.IncludeInMain {
		t.Error("include_in_main did not survive decode")
	}
	if !second.ToastOnUnlockSet || !second.ToastOnUnlock {
		t.Error("toast_on_unlock did not survive decode")
	}
	if !second.ShowPopupOnUnlockSet || second.ShowPopupOnUnlock {
		t.Error("show_popup_on_unlock did not survive decode")
	}
	if len(second.Dependencies) != 1 || second.Dependencies[0] != "cogwheels" {
		t.Errorf("dependencies = %v", second.Dependencies)
	}
	if warns := Warnings(sp); len(warns) != 0 {
		t.Errorf("unexpected warnings: %v", warns)
	}
}

// TestQuestlogNestedShapes: and/or/not nest objectives, choice/random/loot
// nest rewards — recursion is checked, not just the top level.
func TestQuestlogNestedShapes(t *testing.T) {
	sp := mustDecode(t, string(readQuestlogFixture(t, "nested.json")))
	q := sp.Chapters[0].Quests[0]
	if len(q.Objectives) != 1 || q.Objectives[0].Type != "questlog:and" {
		t.Fatalf("top objective = %+v", q.Objectives)
	}
	if len(q.Rewards) != 1 || q.Rewards[0].Type != "questlog:choice" {
		t.Fatalf("top reward = %+v", q.Rewards)
	}

	// The nested values are validated and kept verbatim; a bad child must
	// still fail (see TestQuestlogShapeRejections).
	bad := `{
		"target": "questlog",
		"chapters": [{"filename": "a", "quests": [{
			"id": "q",
			"objectives": [{"type": "questlog:or", "objectives": [
				{"type": "questlog:item_obtain"}
			]}]
		}]}]
	}`
	_, err := Decode([]byte(bad))
	if err == nil {
		t.Fatal("nested objective missing its required field was accepted")
	}
	assertContains(t, err.Error(), `field "item" is required`)
}

// TestQuestlogUnknownKeyIsError: strictness holds at the questlog level too.
func TestQuestlogUnknownKeyIsError(t *testing.T) {
	_, err := Decode(readQuestlogFixture(t, "unknown_key.json"))
	if err == nil {
		t.Fatal("unknown key was accepted")
	}
	assertContains(t, err.Error(), `"flurb"`)
}

// TestQuestlogWrongTargetFields pins the lossy-translation rule in both
// directions: an FTB layout field on a questlog spec and a questlog-only
// field on an FTB spec both fail decode, naming the offending key.
func TestQuestlogWrongTargetFields(t *testing.T) {
	t.Run("ftb field on questlog spec", func(t *testing.T) {
		_, err := Decode(readQuestlogFixture(t, "wrong_target_ftb_field.json"))
		if err == nil {
			t.Fatal("FTB shape field on a questlog spec was accepted")
		}
		assertContains(t, err.Error(), `"shape"`)
		assertContains(t, err.Error(), "target: questlog")
	})
	t.Run("questlog field on ftb spec", func(t *testing.T) {
		_, err := Decode(readQuestlogFixture(t, "wrong_target_questlog_field.json"))
		if err == nil {
			t.Fatal("Questlog sort_order on an FTB spec was accepted")
		}
		assertContains(t, err.Error(), `"sort_order"`)
		assertContains(t, err.Error(), `target is "ftb"`)
		assertContains(t, err.Error(), `"target": "questlog"`)
	})
}

// TestQuestlogUnknownTargetIsError: exactly ftb|questlog, one per spec.
func TestQuestlogUnknownTargetIsError(t *testing.T) {
	_, err := Decode([]byte(`{"target": "fty", "chapters": []}`))
	if err == nil {
		t.Fatal("unknown target was accepted")
	}
	assertContains(t, err.Error(), `target: "fty"`)
}

// TestQuestlogTargetMarker: omitted means FTB (existing specs unchanged),
// and an explicit ftb marker is accepted.
func TestQuestlogTargetMarker(t *testing.T) {
	for _, doc := range []string{
		`{"chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "checkmark"}]}]}]}`,
		`{"target": "ftb", "chapters": [{"filename": "a", "quests": [{"id": "q", "tasks": [{"type": "checkmark"}]}]}]}`,
	} {
		sp := mustDecode(t, doc)
		if sp.Target != schema.TargetFTB {
			t.Errorf("target = %q, want ftb", sp.Target)
		}
	}
}

// TestQuestlogOrderAliasWarns: `order` is decoded (Questlog honours it) but
// reported as deprecated without failing validation.
func TestQuestlogOrderAliasWarns(t *testing.T) {
	sp := mustDecode(t, `{
		"target": "questlog",
		"chapters": [{"filename": "a", "quests": [{
			"id": "q", "order": 5,
			"objectives": [{"type": "questlog:item_obtain", "item": "minecraft:apple"}]
		}]}]
	}`)
	warns := Warnings(sp)
	if len(warns) != 1 {
		t.Fatalf("warnings = %v, want one", warns)
	}
	assertContains(t, warns[0], `"order" is deprecated`)
	assertContains(t, warns[0], "sort_order")
}

// TestQuestlogTypeNormalization: the mod accepts unprefixed type ids and
// normalizes them; the spec does the same and stores the canonical id.
func TestQuestlogTypeNormalization(t *testing.T) {
	sp := mustDecode(t, `{
		"target": "questlog",
		"chapters": [{"filename": "a", "quests": [{
			"id": "q",
			"objectives": [{"type": "item_obtain", "item": "minecraft:apple"}]
		}]}]
	}`)
	if got := sp.Chapters[0].Quests[0].Objectives[0].Type; got != "questlog:item_obtain" {
		t.Errorf("normalized type = %q, want questlog:item_obtain", got)
	}

	_, err := Decode([]byte(`{
		"target": "questlog",
		"chapters": [{"filename": "a", "quests": [{
			"id": "q", "objectives": [{"type": "ftbquests:item", "item": "minecraft:apple"}]
		}]}]
	}`))
	if err == nil {
		t.Fatal("an FTB-namespaced objective type was accepted")
	}
	assertContains(t, err.Error(), `unknown objective type "ftbquests:item"`)
}

// TestQuestlogShapeRejections pins the shape checks the decode layer owns:
// resource-location/tag patterns, required keys, unknown keys, and the
// nested containers.
func TestQuestlogShapeRejections(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		want string
	}{
		{
			"bad resource location",
			`{"target":"questlog","chapters":[{"filename":"a","quests":[{"id":"q","objectives":[{"type":"questlog:visit_dimension","dimension":"Overworld"}]}]}]}`,
			"not a resource location",
		},
		{
			"bad tag",
			`{"target":"questlog","chapters":[{"filename":"a","quests":[{"id":"q","objectives":[{"type":"questlog:block_mine","block":"stone"}]}]}]}`,
			"not a registry id or #tag",
		},
		{
			"item predicate unknown key",
			`{"target":"questlog","chapters":[{"filename":"a","quests":[{"id":"q","objectives":[{"type":"questlog:item_obtain","item":{"id":"minecraft:apple","nope":1}}]}]}]}`,
			`unknown item object field "nope"`,
		},
		{
			"empty objective list",
			`{"target":"questlog","chapters":[{"filename":"a","quests":[{"id":"q","objectives":[{"type":"questlog:and","objectives":[]}]}]}]}`,
			"expected at least one objective",
		},
		{
			"random entry without reward",
			`{"target":"questlog","chapters":[{"filename":"a","quests":[{"id":"q","objectives":[],"rewards":[{"type":"questlog:random","entries":[{"weight":1}]}]}]}]}`,
			`field "reward" is required`,
		},
		{
			"bounds not numeric",
			`{"target":"questlog","chapters":[{"filename":"a","quests":[{"id":"q","objectives":[{"type":"questlog:visit_position","bounds":{"minX":"near"}}]}]}]}`,
			"expected a number",
		},
		{
			"bounds unknown key",
			`{"target":"questlog","chapters":[{"filename":"a","quests":[{"id":"q","objectives":[{"type":"questlog:visit_position","bounds":{"near":1}}]}]}]}`,
			`unknown bounds field "near"`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Decode([]byte(c.doc))
			if err == nil {
				t.Fatalf("accepted %s", c.name)
			}
			assertContains(t, err.Error(), c.want)
		})
	}
}

// TestQuestlogDecodeAs: --target's backing call enforces marker agreement
// and supplies the default when the marker is omitted.
func TestQuestlogDecodeAs(t *testing.T) {
	data := readQuestlogFixture(t, "valid.json")
	sp, err := DecodeAs(data, schema.TargetQuestlog)
	if err != nil {
		t.Fatalf("DecodeAs(questlog): %v", err)
	}
	if sp.Target != schema.TargetQuestlog {
		t.Errorf("target = %q", sp.Target)
	}
	if _, err := DecodeAs(data, schema.TargetFTB); err == nil {
		t.Fatal("DecodeAs accepted a questlog marker as ftb")
	}

	unmarked := []byte(`{"chapters": [{"filename": "a", "quests": [{"id": "q", "objectives": [{"type": "questlog:read"}]}]}]}`)
	sp, err = DecodeAs(unmarked, schema.TargetQuestlog)
	if err != nil {
		t.Fatalf("DecodeAs should supply the default target: %v", err)
	}
	if sp.Target != schema.TargetQuestlog {
		t.Errorf("target = %q, want questlog", sp.Target)
	}
}

// TestQuestlogEncodeFixedPoint: encoding is the inverse of decode for the
// questlog vocabulary — encode(decode(encode(sp))) is byte-identical. (The
// JSON-valued shapes are re-indented by the encoder, so the fixed point is
// compared on output bytes, not raw decoded bytes.)
func TestQuestlogEncodeFixedPoint(t *testing.T) {
	sp, err := Decode(readQuestlogFixture(t, "valid.json"))
	if err != nil {
		t.Fatal(err)
	}
	first, err := Encode(sp)
	if err != nil {
		t.Fatal(err)
	}
	sp2, err := Decode(first)
	if err != nil {
		t.Fatalf("re-decode: %v", err)
	}
	if sp2.Target != schema.TargetQuestlog {
		t.Errorf("re-decoded target = %q", sp2.Target)
	}
	second, err := Encode(sp2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Errorf("encode is not a fixed point:\n--- first\n%s\n--- second\n%s", first, second)
	}
	for _, want := range []string{`"target": "questlog"`, `"objectives"`, `"choices"`} {
		if !bytes.Contains(first, []byte(want)) {
			t.Errorf("encoded questlog spec lost %s", want)
		}
	}
}

// TestFTBSpecStillDefaultsToFTB is the non-regression marker for the pinned
// fixture: adding the marker must not change how existing specs decode.
func TestFTBSpecStillDefaultsToFTB(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "specs", "twenty_quests.json"))
	if err != nil {
		t.Fatal(err)
	}
	sp, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if sp.Target != schema.TargetFTB {
		t.Errorf("pinned spec target = %q, want ftb", sp.Target)
	}
	if !strings.Contains(string(data), `"chapters"`) {
		t.Fatal("fixture unexpectedly missing chapters")
	}
}
