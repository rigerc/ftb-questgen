package gen

// Reward-assignment tests (§8 Reward assignment, the ftb-ques-4vq.5
// scope): the XP fallback curve, the sprinkle policy, authored-reward
// safety, and the scale goldens (same spec × lean/standard/generous,
// byte-diff limited to scaled amounts).

import (
	"strings"
	"testing"

	"ftb-questgen/internal/pack"
	"ftb-questgen/internal/spec"
)

// sprinkleContent is a six-item mod whose document order puts a
// non-finale mod item at index 3 (the sprinkle slot): three roots, two
// depth-1 items, one depth-2 finale.
func sprinkleContent() *pack.Content {
	recipe := func(result string, ingredients ...string) pack.Recipe {
		return pack.Recipe{
			Jar: "spr-1.jar", File: "data/spr/recipes/" + result + ".json",
			Namespace: "spr", Type: "minecraft:crafting_shaped",
			Result: "spr:" + result, Ingredients: ingredients,
		}
	}
	return &pack.Content{
		Items: []string{"spr:a", "spr:b", "spr:c", "spr:d", "spr:e", "spr:f"},
		Names: map[string]string{},
		Recipes: []pack.Recipe{
			recipe("a"),
			recipe("b"),
			recipe("c"),
			recipe("d", "spr:a"),
			recipe("e", "spr:a"),
			recipe("f", "spr:d", "spr:e"),
		},
	}
}

// TestRewardSprinkleAndFinale: the finale tier (deepest quest) rewards
// its own headline item; the sprinkle slot (index 3, a depth-1 item)
// gets a rotated pool item; rewardless quests get the XP fallback.
func TestRewardSprinkleAndFinale(t *testing.T) {
	res, err := Generate(sprinkleContent(), Options{Mod: "spr"})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]*spec.Quest{}
	for _, q := range res.Spec.Chapters[0].Quests {
		byID[q.ID] = q
	}
	// Document order: depth 0 (a, b, c), depth 1 (d, e), depth 2 (f).
	if r := byID["spr.f"].Rewards; len(r) != 1 || r[0].Type != "item" || r[0].StringValue("item") != "spr:f" {
		t.Errorf("finale rewards = %+v, want the headline item", r)
	}
	if r := byID["spr.d"].Rewards; len(r) != 1 || r[0].Type != "item" ||
		r[0].StringValue("item") != "spr:a" || r[0].IntValue("count") != 2 {
		t.Errorf("sprinkle rewards = %+v, want pool[0] spr:a ×2", r)
	}
	for _, id := range []string{"spr.a", "spr.b", "spr.c", "spr.e"} {
		r := byID[id].Rewards
		if len(r) != 1 || r[0].Type != "xp" || r[0].IntValue("xp") != 50 {
			t.Errorf("%s rewards = %+v, want one xp 50 (fallback curve)", id, r)
		}
	}
}

// TestXPFallbackCurve: the curve is base + perChapter × chapterIndex +
// perDepth × depth; with perDepth set, deeper quests pay more.
func TestXPFallbackCurve(t *testing.T) {
	res, err := Generate(sprinkleContent(), Options{Mod: "spr", Rewards: RewardPolicy{
		XPBase: 30, XPPerChapter: 10, XPPerDepth: 5, ItemRewardCap: 4,
	}})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]*spec.Quest{}
	for _, q := range res.Spec.Chapters[0].Quests {
		byID[q.ID] = q
	}
	// depth 0 → 30, depth 1 → 35 (sprinkle quest d is skipped — item
	// reward), depth 2 → 40 is the finale's item reward, so check b (0)
	// and e (1).
	if got := byID["spr.b"].Rewards[0].IntValue("xp"); got != 30 {
		t.Errorf("depth-0 xp = %d, want 30", got)
	}
	if got := byID["spr.e"].Rewards[0].IntValue("xp"); got != 35 {
		t.Errorf("depth-1 xp = %d, want 30 + 5×1", got)
	}
}

// TestScaleLeanStandardGenerous: one spec scaled to 0.5/2 — xp amounts
// and item counts scale floored at 1; random_bonus and everything else
// does not move (the golden diff pins which bytes may change).
func TestScaleLeanStandardGenerous(t *testing.T) {
	res, err := Generate(sprinkleContent(), Options{Mod: "spr"})
	if err != nil {
		t.Fatal(err)
	}
	lean, err := spec.Decode(mustEncode(t, res.Spec))
	if err != nil {
		t.Fatal(err)
	}
	n, err := Scale(lean, 0.5)
	if err != nil || n == 0 {
		t.Fatalf("lean scale: %d scaled, err %v", n, err)
	}
	leanBytes := mustEncode(t, lean)

	// The standard spec is unchanged by a scale of 1.
	std := mustEncode(t, res.Spec)
	sp1, err := spec.Decode(std)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := Scale(sp1, 1); err != nil || n != 0 {
		t.Fatalf("standard scale must be a no-op: %d, %v", n, err)
	}
	if string(mustEncode(t, sp1)) != string(std) {
		t.Error("scale 1 changed the spec")
	}

	// Amounts: xp 50 → 25 (lean); sprinkle count 2 → 1 (floored).
	byID := map[string]*spec.Quest{}
	for _, q := range lean.Chapters[0].Quests {
		byID[q.ID] = q
	}
	if got := byID["spr.b"].Rewards[0].IntValue("xp"); got != 25 {
		t.Errorf("lean xp = %d, want 25", got)
	}
	if got := byID["spr.d"].Rewards[0].IntValue("count"); got != 1 {
		t.Errorf("lean sprinkle count = %d, want 1 (floored)", got)
	}

	// Generous doubles the amounts.
	generous, err := spec.Decode(std)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Scale(generous, 2); err != nil {
		t.Fatal(err)
	}
	if got := generous.Chapters[0].Quests[0].Rewards[0].IntValue("xp"); got != 100 {
		t.Errorf("generous xp = %d, want 100", got)
	}

	// The scale goldens: same spec × 3 scales, byte-diff limited to
	// scaled amounts.
	assertGolden(t, res.Spec, "spr-standard.json")
	goldenDiffersOnlyInAmounts(t, std, leanBytes)
	assertGoldenScaled(t, leanBytes, "spr-lean.json")
}

// TestScaleNegativeError: a non-positive multiplier is an error.
func TestScaleNegativeError(t *testing.T) {
	sp := &spec.Spec{}
	if _, err := Scale(sp, 0); err == nil {
		t.Error("scale 0 must error")
	}
	if _, err := Scale(sp, -2); err == nil {
		t.Error("scale -2 must error")
	}
}

// TestScaleGeneratedFixture pins scale on the golden fixture spec: the
// lean and generous variants of the committed standard spec differ from
// it only on scaled-amount lines.
func TestScaleGeneratedFixture(t *testing.T) {
	sp, _, _ := generateFixture(t, "testcore")
	std := mustEncode(t, sp)

	lean, err := spec.Decode(std)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Scale(lean, 0.5); err != nil {
		t.Fatal(err)
	}
	leanBytes := mustEncode(t, lean)
	goldenDiffersOnlyInAmounts(t, std, leanBytes)
	assertGoldenScaled(t, leanBytes, "testcore-lean.json")

	generous, err := spec.Decode(std)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Scale(generous, 2); err != nil {
		t.Fatal(err)
	}
	genBytes := mustEncode(t, generous)
	goldenDiffersOnlyInAmounts(t, std, genBytes)
	assertGoldenScaled(t, genBytes, "testcore-generous.json")
}

// goldenDiffersOnlyInAmounts diffs two encodings of the same spec at
// different scales: changed lines may only change scaled-amount values
// (xp / xp_levels amounts and item reward counts) — nothing else.
func goldenDiffersOnlyInAmounts(t *testing.T, std, scaled []byte) {
	t.Helper()
	stdLines := strings.Split(string(std), "\n")
	scaledLines := strings.Split(string(scaled), "\n")
	if len(stdLines) != len(scaledLines) {
		t.Fatalf("line count changed: %d vs %d", len(stdLines), len(scaledLines))
	}
	for i := range stdLines {
		if stdLines[i] == scaledLines[i] {
			continue
		}
		if !isAmountLine(stdLines[i]) || !isAmountLine(scaledLines[i]) {
			t.Errorf("line %d differs but is not a scaled amount:\n  std: %s\n  new: %s", i+1, stdLines[i], scaledLines[i])
		}
	}
}

func isAmountLine(line string) bool {
	return strings.Contains(line, `"xp":`) ||
		strings.Contains(line, `"xp_levels":`) ||
		(strings.Contains(line, `"count":`) && !strings.Contains(line, `"item":`))
}

func mustEncode(t *testing.T, sp *spec.Spec) []byte {
	t.Helper()
	data, err := spec.Encode(sp)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// assertGoldenScaled compares scaled bytes against
// testdata/golden/gen/<name> (the three-scale goldens).
func assertGoldenScaled(t *testing.T, data []byte, name string) {
	t.Helper()
	golden := "../../testdata/golden/gen/" + name
	if *update {
		if err := writeFile(golden, data); err != nil {
			t.Fatal(err)
		}
	}
	want, err := readFile(golden)
	if err != nil {
		t.Fatalf("read golden: %v (run with -update)", err)
	}
	if string(want) != string(data) {
		t.Errorf("scaled spec differs from golden %s", name)
	}
}
