package schema

// Per-target dispatch (QUESTLOG-PLAN.md §6 Q2): Registry and LookupFor must
// route to the right registry without disturbing the FTB accessors, which
// stay the pre-Questlog functions.

import "testing"

func TestRegistryDispatchesByTarget(t *testing.T) {
	for _, kind := range []Kind{KindTask, KindReward, KindObjective} {
		if got, want := len(Registry(TargetFTB, kind)), len(ofKind(kind)); got != want {
			t.Errorf("Registry(ftb, %s) = %d types, want %d", kind, got, want)
		}
	}
	if got, want := len(Registry(TargetQuestlog, KindObjective)), len(QuestlogObjectives()); got != want {
		t.Errorf("Registry(questlog, objective) = %d, want %d", got, want)
	}
	if got, want := len(Registry(TargetQuestlog, KindReward)), len(QuestlogRewards()); got != want {
		t.Errorf("Registry(questlog, reward) = %d, want %d", got, want)
	}
	// A kind the target does not define stays empty (a lookup miss is where
	// it becomes an error).
	if got := Registry(TargetQuestlog, KindTask); len(got) != 0 {
		t.Errorf("Registry(questlog, task) = %d types, want 0", len(got))
	}
}

func TestLookupForDispatchesByTarget(t *testing.T) {
	if _, ok := LookupFor(TargetFTB, KindTask, "item"); !ok {
		t.Error("LookupFor(ftb, task, item) missed")
	}
	if _, ok := LookupFor(TargetQuestlog, KindObjective, "questlog:item_obtain"); !ok {
		t.Error("LookupFor(questlog, objective, questlog:item_obtain) missed")
	}
	if _, ok := LookupFor(TargetQuestlog, KindReward, "questlog:experience"); !ok {
		t.Error("LookupFor(questlog, reward, questlog:experience) missed")
	}
	// The vocabularies do not cross: an FTB name is not a Questlog type and
	// vice versa.
	if _, ok := LookupFor(TargetQuestlog, KindTask, "item"); ok {
		t.Error("LookupFor(questlog, task, item) resolved an FTB type")
	}
	if _, ok := LookupFor(TargetFTB, KindReward, "questlog:item"); ok {
		t.Error("LookupFor(ftb, reward, questlog:item) resolved a Questlog type")
	}
}

func TestTargetValid(t *testing.T) {
	for _, target := range []Target{TargetFTB, TargetQuestlog} {
		if !target.Valid() {
			t.Errorf("%q should be valid", target)
		}
	}
	for _, target := range []Target{"", "fty", "FTB"} {
		if target.Valid() {
			t.Errorf("%q should be invalid", target)
		}
	}
}
