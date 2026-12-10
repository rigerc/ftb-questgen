// The Questlog pin-drift test (QUESTLOG-PLAN.md Q1): the same bidirectional
// contract as reference_test.go's FTB check, applied to
// testdata/references/questlog-format.md — every type the pinned reference
// names is registered, every registered type is named, and neither side can
// move silently. The reference itself is pinned to infernalstudios/Questlog
// branch stonecutter @ 0631f2e9 (mod.version 3.6.0).
package schema

import (
	"bufio"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const pinnedQuestlogReference = "../../testdata/references/questlog-format.md"

// questlogReferenceTypes parses the pinned markdown's type headings:
//
//	### Block Mine (`"questlog:block_mine"`)   under "## Objective Types"
//	### Item (`"questlog:item"`)               under "## Reward Types"
//
// returning the full type ids per section, in document order.
func questlogReferenceTypes(t *testing.T) (objectives, rewards []string) {
	t.Helper()
	f, err := os.Open(pinnedQuestlogReference)
	if err != nil {
		t.Fatalf("open pinned reference: %v", err)
	}
	defer f.Close()

	heading := regexp.MustCompile("^### .+\\(`\"([a-z_:]+)\"`\\)")
	section := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch line {
		case "## Objective Types":
			section = "objective"
			continue
		case "## Reward Types":
			section = "reward"
			continue
		}
		if !strings.HasPrefix(line, "### ") {
			continue
		}
		m := heading.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("pinned reference has a level-3 heading this parser does not know: %q — update the parser with the copy", line)
		}
		switch section {
		case "objective":
			objectives = append(objectives, m[1])
		case "reward":
			rewards = append(rewards, m[1])
		default:
			t.Fatalf("heading %q appears before any Objective/Reward Types section", line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan pinned reference: %v", err)
	}
	if len(objectives) == 0 || len(rewards) == 0 {
		t.Fatalf("pinned reference parsed to %d objective / %d reward types — the copy or the parser is broken", len(objectives), len(rewards))
	}
	return objectives, rewards
}

// TestQuestlogRegistryCoversPinnedReference is the bidirectional drift
// check, mirroring TestRegistryCoversPinnedReference for the Questlog
// registry.
func TestQuestlogRegistryCoversPinnedReference(t *testing.T) {
	objectives, rewards := questlogReferenceTypes(t)

	t.Run("objectives", func(t *testing.T) {
		registered := QuestlogObjectives()
		got := make(map[string]bool, len(registered))
		for _, ty := range registered {
			got[ty.Name] = true
		}
		for _, name := range objectives {
			if !got[name] {
				t.Errorf("reference names objective %q; the registry does not have it", name)
			}
		}
		for _, ty := range registered {
			if !contains(objectives, ty.Name) {
				t.Errorf("registry has objective %q; the pinned reference does not name it", ty.Name)
			}
		}
		if len(objectives) != len(registered) {
			t.Errorf("objective counts differ: reference %d, registry %d", len(objectives), len(registered))
		}
	})
	t.Run("rewards", func(t *testing.T) {
		registered := QuestlogRewards()
		got := make(map[string]bool, len(registered))
		for _, ty := range registered {
			got[ty.Name] = true
		}
		for _, name := range rewards {
			if !got[name] {
				t.Errorf("reference names reward %q; the registry does not have it", name)
			}
		}
		for _, ty := range registered {
			if !contains(rewards, ty.Name) {
				t.Errorf("registry has reward %q; the pinned reference does not name it", ty.Name)
			}
		}
		if len(rewards) != len(registered) {
			t.Errorf("reward counts differ: reference %d, registry %d", len(rewards), len(registered))
		}
	})
}

// TestQuestlogRegistryTypesHaveUniqueNames guards the map-by-name lookups.
// The full-id names also cannot collide with the FTB registry's unprefixed
// ones — the two slices never mix, but the invariant is worth pinning
// because QuestlogRewards shares KindReward with the FTB types.
func TestQuestlogRegistryTypesHaveUniqueNames(t *testing.T) {
	seen := map[string]bool{}
	for _, ty := range QuestlogObjectives() {
		if seen[ty.Name] {
			t.Errorf("duplicate questlog objective %s", ty.Name)
		}
		seen[ty.Name] = true
	}
	for _, ty := range QuestlogRewards() {
		if seen[ty.Name] {
			t.Errorf("duplicate questlog reward %s", ty.Name)
		}
		seen[ty.Name] = true
		if _, ok := Lookup(KindReward, ty.Name); ok {
			t.Errorf("questlog reward %s collides with an FTB reward name", ty.Name)
		}
	}
}

// TestQuestlogRequiredFieldsPresent pins the required-field sets the QL2
// spec validator and the emitter rely on. Base fields (required_amount,
// name, icon, translatable; auto_claim, claim_sound, ...) are optional
// everywhere and are not repeated in the expectations.
func TestQuestlogRequiredFieldsPresent(t *testing.T) {
	cases := []struct {
		kind     Kind
		name     string
		required []string
	}{
		{KindObjective, "questlog:block_mine", []string{"block"}},
		{KindObjective, "questlog:block_place", []string{"block"}},
		{KindObjective, "questlog:block_interact", []string{"block"}},
		{KindObjective, "questlog:entity_breed", []string{"entity"}},
		{KindObjective, "questlog:entity_death", []string{"entity"}},
		{KindObjective, "questlog:entity_kill", []string{"entity"}},
		{KindObjective, "questlog:entity_tame", []string{"entity"}},
		{KindObjective, "questlog:entity_approach", []string{"entity", "range"}},
		{KindObjective, "questlog:and", []string{"objectives"}},
		{KindObjective, "questlog:or", []string{"objectives"}},
		{KindObjective, "questlog:not", []string{"objective"}},
		{KindObjective, "questlog:item_craft", []string{"item"}},
		{KindObjective, "questlog:item_drop", []string{"item"}},
		{KindObjective, "questlog:item_equip", []string{"item"}},
		{KindObjective, "questlog:item_obtain", []string{"item"}},
		{KindObjective, "questlog:item_use", []string{"item"}},
		{KindObjective, "questlog:stat", []string{"stat"}},
		{KindObjective, "questlog:trample", nil},
		{KindObjective, "questlog:enchant", nil},
		{KindObjective, "questlog:effect_added", []string{"effect"}},
		{KindObjective, "questlog:visit_biome", []string{"biome"}},
		{KindObjective, "questlog:visit_dimension", []string{"dimension"}},
		{KindObjective, "questlog:visit_position", []string{"bounds"}},
		{KindObjective, "questlog:visit_structure", []string{"structure"}},
		{KindObjective, "questlog:quest_complete", []string{"quest"}},
		{KindObjective, "questlog:read", nil},
		{KindObjective, "questlog:advancement", []string{"advancement"}},
		{KindObjective, "questlog:unobtainable", nil},
		{KindObjective, "questlog:origin", []string{"origin"}},
		{KindReward, "questlog:item", []string{"item"}},
		{KindReward, "questlog:command", []string{"command"}},
		{KindReward, "questlog:experience", []string{"experience"}},
		{KindReward, "questlog:loot_table", []string{"loot_table"}},
		{KindReward, "questlog:choice", []string{"choices"}},
		{KindReward, "questlog:random", []string{"entries"}},
	}
	for _, c := range cases {
		ty, ok := LookupQuestlog(c.kind, c.name)
		if !ok {
			t.Fatalf("type %s/%s not registered", c.kind, c.name)
		}
		var got []string
		for _, f := range ty.Fields {
			if f.Required {
				got = append(got, f.Name)
			}
		}
		sort.Strings(got)
		want := append([]string(nil), c.required...)
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s/%s required = %v, want %v", c.kind, c.name, got, want)
		}
	}
}

// TestQuestlogDriftFieldsPinsTheDocsBugs pins the docs-vs-code findings the
// registry encodes, so a docs-faithful refactor cannot reintroduce them
// (QUESTLOG-PLAN.md §1's authority note: the registry classes win).
func TestQuestlogDriftFieldsPinsTheDocsBugs(t *testing.T) {
	// Drift #1: the experience reward reads `levels`, not the docs' `level`.
	ty, ok := LookupQuestlog(KindReward, "questlog:experience")
	if !ok {
		t.Fatal("questlog:experience not registered")
	}
	if _, ok := ty.Field("levels"); !ok {
		t.Error("questlog:experience must carry `levels` (ExperienceReward.java), not the docs' `level`")
	}
	if _, ok := ty.Field("level"); ok {
		t.Error("questlog:experience must not carry `level` — the mod reads `levels`; a `level` key is a silent no-op")
	}
	// Drifts #2/#3: and/origin are registered even though the docs omit them.
	for _, name := range []string{"questlog:and", "questlog:origin"} {
		if _, ok := LookupQuestlog(KindObjective, name); !ok {
			t.Errorf("%s must stay registered — QuestObjectiveRegistry.java registers it though the docs omit it", name)
		}
	}
}
