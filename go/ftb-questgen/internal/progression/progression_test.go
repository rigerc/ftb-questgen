package progression

// QL4 graph tests: lowering, cycles and reachability (QUESTLOG-PLAN.md §6
// Q4). The fixtures live with the spec fixtures because they are decoded
// specs; Analyze itself is also exercised directly so the QL5/QL6 reuse path
// is pinned.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ftb-questgen/internal/spec"
)

func TestAnalyzeAcyclic(t *testing.T) {
	nodes := []string{"a", "b", "c", "d"}
	deps := map[string][]string{
		"b": {"a"},
		"c": {"a"},
		"d": {"b", "c"},
	}
	g, err := Analyze(nodes, deps)
	if err != nil {
		t.Fatal(err)
	}
	if !g.Acyclic() {
		t.Fatalf("cycles = %v", g.Cycles)
	}
	assertStrings(t, "roots", g.Roots, []string{"a"})
	assertStrings(t, "reachable", g.Reachable, []string{"a", "b", "c", "d"})
	assertStrings(t, "unreachable", g.Unreachable, nil)
}

func TestAnalyzeCycleAndDownstream(t *testing.T) {
	nodes := []string{"root", "a", "b", "down"}
	deps := map[string][]string{
		"a":    {"b"},
		"b":    {"a"},
		"down": {"a"},
	}
	g, err := Analyze(nodes, deps)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Cycles) != 1 {
		t.Fatalf("cycles = %v", g.Cycles)
	}
	// The cycle and everything requiring it never unlock from the root.
	assertStrings(t, "roots", g.Roots, []string{"root"})
	assertStrings(t, "reachable", g.Reachable, []string{"root"})
	assertStrings(t, "unreachable", g.Unreachable, []string{"a", "b", "down"})
	formatted := FormatCycles(g.Cycles)
	if len(formatted) != 1 || !strings.Contains(formatted[0], " -> ") {
		t.Errorf("FormatCycles = %v", formatted)
	}
	if !strings.HasPrefix(formatted[0], "a -> b -> a") {
		t.Errorf("cycle display = %q, want a -> b -> a", formatted[0])
	}
}

func TestAnalyzeUnknownRefNamesBoth(t *testing.T) {
	_, err := Analyze([]string{"questlog:a/one"}, map[string][]string{
		"questlog:a/one": {"questlog:a/ghost"},
	})
	if err == nil {
		t.Fatal("unknown dependency accepted")
	}
	for _, want := range []string{"questlog:a/one", "questlog:a/ghost", "not a quest"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

func TestFromSpecCrossChapterLowering(t *testing.T) {
	sp := decodeFixture(t, "cycle.json")
	g, err := FromSpec(sp)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Cycles) != 1 {
		t.Fatalf("cycles = %v", g.Cycles)
	}
	// Cross-chapter edges are lowered to full ids — the QL4 scope decision.
	assertStrings(t, "cycle", g.Cycles[0], []string{"questlog:alpha/one", "questlog:beta/two"})
}

func TestFromSpecDanglingNamesQuests(t *testing.T) {
	sp := decodeFixture(t, "dangling.json")
	_, err := FromSpec(sp)
	if err == nil {
		t.Fatal("dangling dependency accepted")
	}
	for _, want := range []string{"questlog:create/start", `"ghost"`, "not a quest"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

func TestQuestAndChapterIDs(t *testing.T) {
	if got := QuestID("create", "cogwheels"); got != "questlog:create/cogwheels" {
		t.Errorf("QuestID = %q", got)
	}
	if got := QuestID("create", "nested/wheel"); got != "questlog:create/nested/wheel" {
		t.Errorf("nested QuestID = %q", got)
	}
	if got := ChapterID("create"); got != "questlog:create" {
		t.Errorf("ChapterID = %q", got)
	}
}

// --- helpers -------------------------------------------------------------

func decodeFixture(t *testing.T, name string) *spec.Spec {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "specs", "questlog", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	sp, err := spec.Decode(data)
	if err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	return sp
}

func assertStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}
