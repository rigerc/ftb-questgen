package schema

import (
	"bufio"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The pinned reference copy the coverage test reads. PLAN.md §10: "a test
// asserts the registry covers every type named in
// references/tasks-and-rewards.md (the markdown is copied into testdata/
// with a pin comment so drift is a test failure, not a runtime surprise)."
const pinnedReference = "../../testdata/references/tasks-and-rewards.md"

// referenceTypes parses the pinned markdown's type headings:
//
//	### Item Task (`"item"`)     under "## Task Types"
//	### Item Reward (`"item"`)   under "## Reward Types"
//
// returning the type names per section, in document order.
func referenceTypes(t *testing.T) (tasks, rewards []string) {
	t.Helper()
	f, err := os.Open(pinnedReference)
	if err != nil {
		t.Fatalf("open pinned reference: %v", err)
	}
	defer f.Close()

	heading := regexp.MustCompile("^### .+\\(`\"([a-z_]+)\"`\\)")
	section := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch line {
		case "## Task Types":
			section = "task"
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
		case "task":
			tasks = append(tasks, m[1])
		case "reward":
			rewards = append(rewards, m[1])
		default:
			t.Fatalf("heading %q appears before any Task/Reward Types section", line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan pinned reference: %v", err)
	}
	if len(tasks) == 0 || len(rewards) == 0 {
		t.Fatalf("pinned reference parsed to %d task / %d reward types — the copy or the parser is broken", len(tasks), len(rewards))
	}
	return tasks, rewards
}

// TestRegistryCoversPinnedReference is the bidirectional drift check: every
// type named in the pinned markdown is registered, and every registered type
// is named in it. Both directions must fail loudly so neither the registry
// nor the reference copy can move silently.
func TestRegistryCoversPinnedReference(t *testing.T) {
	tasks, rewards := referenceTypes(t)

	t.Run("tasks", func(t *testing.T) {
		registered := Tasks()
		got := make(map[string]bool, len(registered))
		for _, ty := range registered {
			got[ty.Name] = true
		}
		for _, name := range tasks {
			if !got[name] {
				t.Errorf("reference names task %q; the registry does not have it", name)
			}
		}
		for _, ty := range registered {
			if !contains(tasks, ty.Name) {
				t.Errorf("registry has task %q; the pinned reference does not name it", ty.Name)
			}
		}
		if len(tasks) != len(registered) {
			t.Errorf("task counts differ: reference %d, registry %d", len(tasks), len(registered))
		}
	})
	t.Run("rewards", func(t *testing.T) {
		registered := Rewards()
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

// TestRegistryTypesHaveUniqueNames guards the map-by-name lookups.
func TestRegistryTypesHaveUniqueNames(t *testing.T) {
	seen := map[string]bool{}
	for _, ty := range registry {
		key := string(ty.Kind) + "/" + ty.Name
		if seen[key] {
			t.Errorf("duplicate registry entry %s", key)
		}
		seen[key] = true
	}
}

// TestRequiredFieldsPresent pins the required-field sets the emitter and the
// spec validator rely on (the acceptance's "required fields").
func TestRequiredFieldsPresent(t *testing.T) {
	cases := []struct {
		kind     Kind
		name     string
		required []string
	}{
		{KindTask, "item", []string{"item"}},
		{KindTask, "checkmark", nil},
		{KindTask, "kill", []string{"entity", "value"}},
		{KindTask, "location", []string{"dimension", "position", "radius"}},
		{KindTask, "advancement", []string{"advancement"}},
		{KindTask, "dimension", []string{"dimension"}},
		{KindTask, "stat", []string{"stat", "value"}},
		{KindTask, "biome", []string{"biome"}},
		{KindTask, "structure", []string{"structure"}},
		{KindTask, "stage", []string{"stage"}},
		{KindTask, "fluid", []string{"fluid", "amount"}},
		{KindTask, "energy", []string{"value"}},
		{KindReward, "item", []string{"item"}},
		{KindReward, "xp", []string{"xp"}},
		{KindReward, "xp_levels", []string{"xp_levels"}},
		{KindReward, "command", []string{"command"}},
		{KindReward, "choice", []string{"table"}},
		{KindReward, "all_table", []string{"table"}},
		{KindReward, "random", []string{"table"}},
		{KindReward, "loot", []string{"table"}},
		{KindReward, "advancement", []string{"advancement"}},
		{KindReward, "toast", []string{"description"}},
		{KindReward, "stage", []string{"stage"}},
		{KindReward, "custom", nil},
	}
	for _, c := range cases {
		ty, ok := Lookup(c.kind, c.name)
		if !ok {
			t.Fatalf("type %s/%s not registered", c.kind, c.name)
		}
		var got []string
		for _, f := range ty.Fields {
			if f.Required {
				got = append(got, f.Name)
			}
		}
		if strings.Join(got, ",") != strings.Join(c.required, ",") {
			t.Errorf("%s/%s required = %v, want %v", c.kind, c.name, got, c.required)
		}
	}
}

// TestItemRewardCarriesCountAndBonus pins the M4 acceptance's reward shape:
// item rewards carry count / random_bonus, and the item field accepts either
// form.
func TestItemRewardCarriesCountAndBonus(t *testing.T) {
	ty, ok := Lookup(KindReward, "item")
	if !ok {
		t.Fatal("reward item not registered")
	}
	for _, name := range []string{"count", "random_bonus"} {
		if f, ok := ty.Field(name); !ok || f.Shape != ShapeInt || f.Required {
			t.Errorf("reward item field %q = %+v (want optional int)", name, f)
		}
	}
	if f, ok := ty.Field("item"); !ok || f.Shape != ShapeItemRef || !f.Required {
		t.Errorf("reward item field item = %+v (want required itemref)", f)
	}
}

// TestPassThrough pins auto/team_reward on rewards and nothing on tasks.
func TestPassThrough(t *testing.T) {
	rp := PassThrough(KindReward)
	if len(rp) != 2 || rp[0].Name != "auto" || rp[1].Name != "team_reward" {
		t.Errorf("reward pass-through = %+v", rp)
	}
	if tp := PassThrough(KindTask); len(tp) != 0 {
		t.Errorf("task pass-through = %+v (want none)", tp)
	}
	if err := AutoMode("invisible"); err != nil {
		t.Errorf("AutoMode(invisible): %v", err)
	}
	for _, bad := range []string{"", "on", " Invisible"} {
		if err := AutoMode(bad); err == nil {
			t.Errorf("AutoMode(%q): expected an error", bad)
		}
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
