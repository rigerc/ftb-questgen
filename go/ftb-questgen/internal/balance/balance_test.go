package balance

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/rewardpolicy"
)

var update = flag.Bool("update", false, "regenerate the balance goldens")

func fixtureBook(t *testing.T, name string) (*book.Book, string) {
	t.Helper()
	dir := filepath.Join("..", "..", "testdata", "balance", name)
	b, err := book.Load(dir)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return b, dir
}

// TestBalanceFlaggedFixture is §10's balance test list on one book: one 8×
// XP reward (flags), one 64-item reward (flags), one table at
// P(nothing) = 0.75 (flags), one quest with no reward — counted, not
// flagged (§10's parenthetical pins that a reward-less quest WITH tasks is
// a metric, not a flag).
func TestBalanceFlaggedFixture(t *testing.T) {
	b, _ := fixtureBook(t, "flagged")
	rep := Analyze(b, rewardpolicy.Default())

	wantKinds := []string{FlagXPOutlier, FlagXPCurve, FlagItemOutlier, FlagStingyTable}
	if len(rep.Flags) != len(wantKinds) {
		t.Fatalf("flags = %v, want kinds %v", flagKinds(rep), wantKinds)
	}
	for i, k := range wantKinds {
		if rep.Flags[i].Kind != k {
			t.Errorf("flag[%d].kind = %q, want %q", i, rep.Flags[i].Kind, k)
		}
	}

	xp := rep.Flags[0]
	if xp.Value == nil || *xp.Value != 400 || xp.Ratio == nil || *xp.Ratio != 4.57 {
		t.Errorf("xp outlier = %v, want 400 xp at ratio 4.57 (median 87.5)", xp)
	}
	if xp.Chapter != "alpha.snbt" || xp.Reward != "2E2E2E2E2E2E2E2E" || xp.Quest != "Jackpot" {
		t.Errorf("xp outlier identifies %s/%s/%q, want alpha/2E…/Jackpot", xp.Chapter, xp.Reward, xp.Quest)
	}

	curve := rep.Flags[1]
	if curve.Chapter != "alpha.snbt" || curve.Value == nil || *curve.Value != 450 || curve.Expected == nil || *curve.Expected != 150 {
		t.Errorf("xp curve = %v, want alpha total 450 vs expected 150 (3 quests × curve(0))", curve)
	}

	item := rep.Flags[2]
	if item.Item != "minecraft:iron_ingot" || item.Value == nil || *item.Value != 64 {
		t.Errorf("item outlier = %v, want iron_ingot ×64 (the object form the Python regex cannot read)", item)
	}
	if item.Reward != "5E1E1E1E1E1E1E1E" {
		t.Errorf("item outlier reward id = %q, want 5E1E1E1E1E1E1E1E", item.Reward)
	}

	stingy := rep.Flags[3]
	if stingy.Table != "kit" || stingy.PaysNothing == nil || *stingy.PaysNothing != 0.75 {
		t.Errorf("stingy table = %v, want kit at P(nothing) 0.75", stingy)
	}

	// The no-reward quest is counted, not flagged.
	if len(rep.Chapters[0].NoRewards) != 1 || rep.Chapters[0].NoRewards[0] != "Quiet quest" {
		t.Errorf("alpha no_rewards = %v, want [Quiet quest] (counted)", rep.Chapters[0].NoRewards)
	}

	s := rep.Summary
	if s.Chapters != 3 || s.Quests != 8 || s.XPRewards != 6 || s.ItemRewards != 2 || s.TableRewards != 1 {
		t.Errorf("summary = %+v, want 3 chapters / 8 quests / 6 xp + 2 item + 1 table", s)
	}
	if s.XPMedian != 87.5 || s.ItemCountMedian != 33 {
		t.Errorf("medians = %v/%v, want 87.5/33 (the Python oracle's values)", s.XPMedian, s.ItemCountMedian)
	}
	if s.NoRewardQuests != 1 || s.StackScaleRewards != 1 || s.CommandRewards != 0 {
		t.Errorf("counts = %+v, want 1 no-reward, 1 stack-scale, 0 command", s)
	}
}

// TestBalanceCleanFixture: §10's "a clean book that must report zero
// flags" — curve-conformant xp everywhere, sane item counts, a table well
// under the empty ceiling.
func TestBalanceCleanFixture(t *testing.T) {
	b, _ := fixtureBook(t, "clean")
	rep := Analyze(b, rewardpolicy.Default())
	if len(rep.Flags) != 0 {
		t.Fatalf("flags = %v, want zero", flagKinds(rep))
	}
	if rep.Summary.XPMedian != 62.5 || rep.Summary.ItemCountMedian != 3 {
		t.Errorf("medians = %v/%v, want 62.5/3", rep.Summary.XPMedian, rep.Summary.ItemCountMedian)
	}
	// xp and xp_levels kept separate (§9): the one xp_levels reward is a
	// separate metric everywhere.
	if rep.Summary.XPRewards != 4 || rep.Summary.XPLevelsRewards != 1 {
		t.Errorf("xp split = %d/%d, want 4/1", rep.Summary.XPRewards, rep.Summary.XPLevelsRewards)
	}
	beta := rep.Chapters[1]
	if beta.XPLevelsTotal != 5 {
		t.Errorf("beta xp_levels_total = %d, want 5", beta.XPLevelsTotal)
	}
	if got := rep.Tables[0]; got.Name != "supplies" || got.PaysNothing != 0.09 || got.ReferencedBy != 1 {
		t.Errorf("supplies = %+v, want pays 0.09, referenced by 1 quest", got)
	}
}

// TestBalanceMiscFixture pins the §9 policy flags the Python regex oracle
// cannot compute — exactly these four kinds, and none of the Python-parity
// kinds (only one xp reward in the book, so the median flag cannot fire).
func TestBalanceMiscFixture(t *testing.T) {
	b, _ := fixtureBook(t, "misc")
	rep := Analyze(b, rewardpolicy.Default())

	wantKinds := []string{FlagXPCurve, FlagEmptyQuest, FlagCommandReward, FlagDuplicate}
	if len(rep.Flags) != len(wantKinds) {
		t.Fatalf("flags = %v, want kinds %v", flagKinds(rep), wantKinds)
	}
	for i, k := range wantKinds {
		if rep.Flags[i].Kind != k {
			t.Errorf("flag[%d].kind = %q, want %q", i, rep.Flags[i].Kind, k)
		}
	}

	if rep.Chapters[0].XPByDepth[0] != (DepthTotal{Depth: 0, Total: 1000}) {
		t.Errorf("xp_by_depth = %v, want depth 0 → 1000", rep.Chapters[0].XPByDepth)
	}
	// The chain q1 → q2 → q3 gives depths 0, 1, 2.
	depths := map[string]int{}
	for _, qr := range rep.Chapters[0].QuestRows {
		depths[qr.ID] = qr.Depth
	}
	if depths["2C2C2C2C2C2C2C2C"] != 1 || depths["3C3C3C3C3C3C3C3C"] != 2 {
		t.Errorf("depths = %v, want the chain 0/1/2", depths)
	}
	if rep.Flags[3].Detail != "minecraft:iron_ingot is rewarded 2× in one quest" {
		t.Errorf("duplicate detail = %q", rep.Flags[3].Detail)
	}
}

// TestBalanceGoldenJSON is the §10 golden metrics JSON: drift is visible.
// Regenerate with `go test ./internal/balance -update`.
func TestBalanceGoldenJSON(t *testing.T) {
	for _, name := range []string{"flagged", "clean", "misc"} {
		t.Run(name, func(t *testing.T) {
			b, dir := fixtureBook(t, name)
			rep := Analyze(b, rewardpolicy.Default())
			got, err := json.MarshalIndent(rep, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			golden := filepath.Join("..", "..", "testdata", "golden", "balance", name+".json")
			if *update {
				if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("golden: %v (run go test ./internal/balance -update)", err)
			}
			if string(want) != string(got) {
				t.Errorf("%s metrics drifted from the golden (diff follows)\n--- want\n%s\n--- got\n%s", dir, want, got)
			}
		})
	}
}

// TestBalancePythonParity pins the three Python-oracle findings recorded
// from `python3 skill/scripts/balance_report.py testdata/balance/flagged
// --json` (run before the Go expectation was written — the M2 procedure):
// xp outlier 400 @ 4.57× of 87.5; item outlier 64 (item "?" there — the
// regex cannot read the object form — Go names it); stingy table kit 0.75.
// Go's fourth flag (xp curve) is §9's addition, deliberately absent from
// the oracle.
func TestBalancePythonParity(t *testing.T) {
	b, _ := fixtureBook(t, "flagged")
	rep := Analyze(b, rewardpolicy.Default())

	type want struct {
		kind    string
		chapter string
		id      string
		quest   string
		value   int64
		ratio   float64
		median  float64
	}
	wants := []want{
		{"xp outlier", "alpha.snbt", "2E2E2E2E2E2E2E2E", "Jackpot", 400, 4.57, 87.5},
		{"item outlier", "beta.snbt", "5E1E1E1E1E1E1E1E", "Stack of iron", 64, 0, 33},
	}
	for _, w := range wants {
		found := false
		for _, f := range rep.Flags {
			if f.Kind != w.kind || f.Chapter != w.chapter || f.Reward != w.id || f.Quest != w.quest {
				continue
			}
			if w.value != 0 && (f.Value == nil || *f.Value != w.value) {
				continue
			}
			if w.ratio != 0 && (f.Ratio == nil || *f.Ratio != w.ratio) {
				continue
			}
			if f.Median == nil || *f.Median != w.median {
				continue
			}
			found = true
			break
		}
		if !found {
			t.Errorf("Python finding %+v not reproduced by Go (flags: %v)", w, rep.Flags)
		}
	}
	// Stingy table: same numbers as the oracle's.
	for _, f := range rep.Flags {
		if f.Kind == FlagStingyTable && f.Table == "kit" && *f.EmptyWeight == 90 && *f.WeightSum == 30 && *f.PaysNothing == 0.75 {
			return
		}
	}
	t.Errorf("stingy table flag for kit not reproduced (flags: %v)", rep.Flags)
}

// TestBalanceNoChapters: a book with no chapters yields an empty report,
// never a failure — report-only (§9's exit contract is the CLI's).
func TestBalanceNoChapters(t *testing.T) {
	dir := t.TempDir()
	b, err := book.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	rep := Analyze(b, rewardpolicy.Default())
	if len(rep.Chapters) != 0 || len(rep.Flags) != 0 {
		t.Errorf("empty book report = %d chapters / %d flags, want 0/0", len(rep.Chapters), len(rep.Flags))
	}
}

// TestBalancePolicyDriftFlag: the tolerance band is the policy's, not
// hardcoded — a book within the default band flags when the policy
// tightens.
func TestBalancePolicyDriftFlag(t *testing.T) {
	b, _ := fixtureBook(t, "clean")

	// Default policy: clean.
	if rep := Analyze(b, rewardpolicy.Default()); len(rep.Flags) != 0 {
		t.Fatalf("default policy flags = %v, want zero", flagKinds(rep))
	}
	// Tighten the tolerance: alpha's chapter total (100) sits inside 2×
	// but outside 1.1× of its expected 100? No — 100 == 100 exactly; use
	// beta via a policy whose curve expects more per chapter.
	p := rewardpolicy.Default()
	p.XP.PerChapter = 10 // expected beta = 2 × 60 = 120, actual 150 → inside 2× band
	if rep := Analyze(b, p); len(rep.Flags) != 0 {
		t.Fatalf("PerChapter 10 flags = %v, want zero", flagKinds(rep))
	}
	p.XP.Tolerance = 1.1 // 150/120 = 1.25 → outside
	rep := Analyze(b, p)
	if len(rep.Flags) != 1 || rep.Flags[0].Kind != FlagXPCurve || rep.Flags[0].Chapter != "beta.snbt" {
		t.Errorf("tight policy flags = %v, want one xp curve flag on beta", flagKinds(rep))
	}
}

func flagKinds(rep *Report) []string {
	var kinds []string
	for _, f := range rep.Flags {
		kinds = append(kinds, f.Kind)
	}
	return kinds
}
