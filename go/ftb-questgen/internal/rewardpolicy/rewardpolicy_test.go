package rewardpolicy

import (
	"os"
	"path/filepath"
	"testing"

	"ftb-questgen/internal/schema"
	"ftb-questgen/internal/spec"
)

// TestDefaultIsTheDocumentedCurve pins §9's JSON defaults: they ARE the
// generator's curve (4vq.6: one policy object for gen and balance).
func TestDefaultIsTheDocumentedCurve(t *testing.T) {
	p := Default()
	if p.XP != (Curve{Base: 50, PerChapter: 25, PerDepth: 0, Tolerance: 2.0}) {
		t.Errorf("default curve = %+v, want base 50 / perChapter 25 / perDepth 0 / tolerance 2.0", p.XP)
	}
	if p.Items != (Items{Outlier: 6.0, StackScale: 64}) {
		t.Errorf("default items = %+v, want outlier 6.0 / stackScale 64", p.Items)
	}
	if p.Tables != (Tables{MaxEmptyChance: 0.5}) {
		t.Errorf("default tables = %+v, want maxEmptyChance 0.5", p.Tables)
	}
	if p.Scale != ScaleStandardMult || p.Strict {
		t.Errorf("default scale/strict = %v/%v, want 1/false", p.Scale, p.Strict)
	}
	// The curve is the generator's documented one: base + perChapter × idx.
	if got := p.XP.XP(0, 0); got != 50 {
		t.Errorf("curve(0,0) = %g, want 50", got)
	}
	if got := p.XP.XP(1, 0); got != 75 {
		t.Errorf("curve(1,0) = %g, want 75", got)
	}
	if got := Default(); got.XP.XP(2, 0) != 100 {
		t.Errorf("curve(2,0) = %g, want 100", got.XP.XP(2, 0))
	}
}

func TestCurvePerDepth(t *testing.T) {
	c := Curve{Base: 50, PerChapter: 25, PerDepth: 10, Tolerance: 2.0}
	if got := c.XP(0, 3); got != 80 {
		t.Errorf("curve(0,3) with perDepth 10 = %g, want 80", got)
	}
}

func TestScaleMultNames(t *testing.T) {
	for name, want := range map[string]float64{"lean": 0.5, "standard": 1, "generous": 2} {
		if got, err := ScaleMult(name); err != nil || got != want {
			t.Errorf("ScaleMult(%q) = %v, %v; want %v", name, got, err, want)
		}
	}
	if _, err := ScaleMult("huge"); err == nil {
		t.Error("ScaleMult(\"huge\") must error — the flag never silently means standard")
	}
}

func TestDecodePolicyOverlay(t *testing.T) {
	// Missing keys keep defaults; present keys override.
	p, err := DecodePolicy([]byte(`{"xp": {"perDepth": 5, "tolerance": 1.5}, "scale": 2.0}`))
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.XP.PerDepth = 5
	want.XP.Tolerance = 1.5
	want.Scale = 2.0
	if p != want {
		t.Errorf("overlay = %+v, want %+v", p, want)
	}
}

func TestDecodePolicyUnknownKey(t *testing.T) {
	_, err := DecodePolicy([]byte(`{"xp": {"bass": 50}}`))
	if err == nil {
		t.Fatal("unknown key must error — a typo'd key must never silently leave the default in place")
	}
}

func TestDecodePolicyInvalid(t *testing.T) {
	for _, doc := range []string{
		`{"xp": {"tolerance": 0}}`,
		`{"items": {"outlier": -1}}`,
		`{"items": {"stackScale": 0}}`,
		`{"tables": {"maxEmptyChance": 1.5}}`,
		`{"scale": 0}`,
	} {
		if _, err := DecodePolicy([]byte(doc)); err == nil {
			t.Errorf("DecodePolicy(%s) must fail validation", doc)
		}
	}
}

func TestDecodePolicyFileFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "rewardpolicy", "generous.json"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := DecodePolicy(data)
	if err != nil {
		t.Fatal(err)
	}
	if p.Scale != ScaleGenerousMult || p.XP.PerDepth != 10 {
		t.Errorf("fixture policy = %+v, want generous scale + perDepth 10", p)
	}
}

func TestApplyScaleXPAndItems(t *testing.T) {
	sp := &spec.Spec{Chapters: []*spec.Chapter{{
		Quests: []*spec.Quest{{
			Rewards: []*spec.Object{
				// xp amount scales: 100 → 200 generous, 50 lean.
				mustObject(t, "xp", "xp", spec.Int(100)),
				// xp_levels scales too: 6 → 12 generous.
				mustObject(t, "xp_levels", "xp_levels", spec.Int(6)),
				// item object-form count scales; random_bonus never does.
				{
					Kind: schema.KindReward, Type: "item",
					Fields: []spec.Field{
						{Name: "item", Value: &spec.ItemRef{ID: "minecraft:x", Obj: &spec.Item{ID: "minecraft:x", Count: i64p(4)}}},
						{Name: "random_bonus", Value: spec.Int(3)},
					},
				},
				// item string-form count scales via the standalone field.
				{
					Kind: schema.KindReward, Type: "item",
					Fields: []spec.Field{
						{Name: "item", Value: &spec.ItemRef{ID: "minecraft:y"}},
						{Name: "count", Value: spec.Int(9)},
					},
				},
			},
		}},
	}}}

	if err := ApplyScale(sp, 0.5); err != nil {
		t.Fatal(err)
	}
	q := sp.Chapters[0].Quests[0]
	if got := q.Rewards[0].IntValue("xp"); got != 50 {
		t.Errorf("lean xp = %d, want 50", got)
	}
	if got := q.Rewards[1].IntValue("xp_levels"); got != 3 {
		t.Errorf("lean xp_levels = %d, want 3", got)
	}
	if _, cp, _ := q.Rewards[2].ItemOf(); *cp != 2 {
		t.Errorf("lean item count = %d, want 2", *cp)
	}
	if got := q.Rewards[2].IntValue("random_bonus"); got != 3 {
		t.Errorf("random_bonus scaled to %d, want untouched 3", got)
	}
	if got := q.Rewards[3].IntValue("count"); got != 4 {
		t.Errorf("lean string-form count = %d, want 4", got)
	}

	// Floor at 1: lean never zeroes a reward.
	tiny := &spec.Spec{Chapters: []*spec.Chapter{{
		Quests: []*spec.Quest{{Rewards: []*spec.Object{mustObject(t, "xp", "xp", spec.Int(1))}}},
	}}}
	if err := ApplyScale(tiny, 0.5); err != nil {
		t.Fatal(err)
	}
	if got := tiny.Chapters[0].Quests[0].Rewards[0].IntValue("xp"); got != 1 {
		t.Errorf("floored xp = %d, want 1 (lean never zeroes a reward)", got)
	}
}

func TestApplyScaleIdentityAndGuards(t *testing.T) {
	sp := &spec.Spec{Chapters: []*spec.Chapter{{
		Quests: []*spec.Quest{{Rewards: []*spec.Object{mustObject(t, "xp", "xp", spec.Int(50))}}},
	}}}
	if err := ApplyScale(sp, 1); err != nil {
		t.Fatal(err)
	}
	if got := sp.Chapters[0].Quests[0].Rewards[0].IntValue("xp"); got != 50 {
		t.Errorf("standard scale changed %d", got)
	}
	if err := ApplyScale(sp, 0); err == nil {
		t.Error("mult 0 must error")
	}
	if err := ApplyScale(sp, -2); err == nil {
		t.Error("negative mult must error")
	}
}

func i64p(v int64) *int64 { return &v }

func mustObject(t *testing.T, kind, name string, value spec.Value) *spec.Object {
	t.Helper()
	var k schema.Kind
	switch kind {
	case "xp":
		k = schema.KindReward
	case "xp_levels":
		k = schema.KindReward
	}
	return &spec.Object{Kind: k, Type: name, Fields: []spec.Field{{Name: name, Value: value}}}
}
