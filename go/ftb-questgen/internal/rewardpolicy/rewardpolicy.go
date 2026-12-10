// Package rewardpolicy is the ONE reward-balance policy shared by the
// generator and the balance report (rewards epic ftb-ques-4vq.6, PLAN.md
// §9): the generator's XP fallback curve
//
//	xp = base + perChapter × chapterIndex (+ perDepth × quest depth)
//
// and the build-time reward scale (`--reward lean|standard|generous`,
// mult 0.5 / 1 / 2). Generation writes the curve; balance checks the result
// against it — the same Policy object feeds both (`generate --rewards`
// policy file ↔ `balance --policy`), so the expected numbers can never
// drift apart the way two separately-maintained defaults would.
//
// internal/gen (M7, parallel work) consumes this package for its XP
// fallback and `--reward` scaling instead of carrying its own copy; when
// that lands, this comment is the pointer. Until then the package is
// exercised by internal/balance and the scale-symmetry fixture
// (testdata/specs/reward_curve.json).
package rewardpolicy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// Curve is the generator's XP fallback curve (PLAN.md §8: a quest that ends
// with no rewards gets one `xp` reward of exactly this amount). Defaults
// are AAG's curve and §9's defaults.
type Curve struct {
	Base       float64 `json:"base"`       // default 50
	PerChapter float64 `json:"perChapter"` // default 25
	PerDepth   float64 `json:"perDepth"`   // default 0 (§9's perDepth term, 4vq.6)
	Tolerance  float64 `json:"tolerance"`  // default 2.0: actual/expected ratio band
}

// XP returns the reward a quest at the given chapter index (0-based,
// order_index) and dependency depth earns from the curve.
func (c Curve) XP(chapterIndex, depth int) float64 {
	return c.Base + c.PerChapter*float64(chapterIndex) + c.PerDepth*float64(depth)
}

// Items policy: median-based outlier ratio and the stack-scale threshold
// (a count at or above StackScale reads as "the pack was being scaled, not
// balanced" — §9's `>= 64`).
type Items struct {
	Outlier    float64 `json:"outlier"`    // default 6.0
	StackScale int64   `json:"stackScale"` // default 64
}

// Tables policy: how often a reward table may pay nothing before it reads
// as stingy (P(nothing) = empty_weight / (empty_weight + weight_sum)).
type Tables struct {
	MaxEmptyChance float64 `json:"maxEmptyChance"` // default 0.5
}

// Policy is the whole reward policy. Every field is optional in the JSON
// file — missing keys keep their defaults — so one file can name only the
// keys a book means to change.
type Policy struct {
	XP     Curve   `json:"xp"`
	Items  Items   `json:"items"`
	Tables Tables  `json:"tables"`
	Scale  float64 `json:"scale"`  // the --reward level the book was built at; 1 = standard
	Strict bool    `json:"strict"` // promote flags to a non-zero exit (--strict)
}

// Scale multipliers for the generator's `--reward` levels (PLAN.md §8:
// scales xp/xp_levels amounts and item counts, floored at 1; item
// random_bonus is never scaled).
const (
	ScaleLeanMult     = 0.5
	ScaleStandardMult = 1.0
	ScaleGenerousMult = 2.0
)

// ScaleMult maps a `--reward` level name to its multiplier. Unknown names
// are an error — the flag must never silently mean standard.
func ScaleMult(name string) (float64, error) {
	switch name {
	case "lean":
		return ScaleLeanMult, nil
	case "standard":
		return ScaleStandardMult, nil
	case "generous":
		return ScaleGenerousMult, nil
	}
	return 0, fmt.Errorf("unknown reward scale %q (lean, standard, generous)", name)
}

// Default is the policy §9 documents: the generator's own curve at
// standard scale, so a generated book balances clean with no policy file.
func Default() Policy {
	return Policy{
		XP:     Curve{Base: 50, PerChapter: 25, PerDepth: 0, Tolerance: 2.0},
		Items:  Items{Outlier: 6.0, StackScale: 64},
		Tables: Tables{MaxEmptyChance: 0.5},
		Scale:  ScaleStandardMult,
		Strict: false,
	}
}

// rawPolicy carries pointers so Decode can overlay a policy file onto the
// defaults key by key (§9: "all optional").
type rawPolicy struct {
	XP *struct {
		Base       *float64 `json:"base"`
		PerChapter *float64 `json:"perChapter"`
		PerDepth   *float64 `json:"perDepth"`
		Tolerance  *float64 `json:"tolerance"`
	} `json:"xp"`
	Items *struct {
		Outlier    *float64 `json:"outlier"`
		StackScale *int64   `json:"stackScale"`
	} `json:"items"`
	Tables *struct {
		MaxEmptyChance *float64 `json:"maxEmptyChance"`
	} `json:"tables"`
	Scale  *float64 `json:"scale"`
	Strict *bool    `json:"strict"`
}

// DecodePolicy parses a policy JSON file (balance --policy, generate
// --rewards). Unknown keys are errors — a typo'd key must never silently
// leave the default in place. Missing keys keep Default's values. The
// returned error aggregates every problem in the file.
func DecodePolicy(data []byte) (Policy, error) {
	p := Default()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var raw rawPolicy
	if err := dec.Decode(&raw); err != nil {
		return Policy{}, fmt.Errorf("rewardpolicy: %w", err)
	}
	// Trailing content is as suspect as an unknown key.
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		if err == nil {
			return Policy{}, fmt.Errorf("rewardpolicy: unexpected second JSON value")
		}
		return Policy{}, fmt.Errorf("rewardpolicy: %w", err)
	}
	if raw.XP != nil {
		if raw.XP.Base != nil {
			p.XP.Base = *raw.XP.Base
		}
		if raw.XP.PerChapter != nil {
			p.XP.PerChapter = *raw.XP.PerChapter
		}
		if raw.XP.PerDepth != nil {
			p.XP.PerDepth = *raw.XP.PerDepth
		}
		if raw.XP.Tolerance != nil {
			p.XP.Tolerance = *raw.XP.Tolerance
		}
	}
	if raw.Items != nil {
		if raw.Items.Outlier != nil {
			p.Items.Outlier = *raw.Items.Outlier
		}
		if raw.Items.StackScale != nil {
			p.Items.StackScale = *raw.Items.StackScale
		}
	}
	if raw.Tables != nil && raw.Tables.MaxEmptyChance != nil {
		p.Tables.MaxEmptyChance = *raw.Tables.MaxEmptyChance
	}
	if raw.Scale != nil {
		p.Scale = *raw.Scale
	}
	if raw.Strict != nil {
		p.Strict = *raw.Strict
	}
	if err := p.validate(); err != nil {
		return Policy{}, err
	}
	return p, nil
}

func (p Policy) validate() error {
	problems := []string{}
	if p.XP.Tolerance <= 0 {
		problems = append(problems, fmt.Sprintf("xp.tolerance %g must be > 0", p.XP.Tolerance))
	}
	if p.Items.Outlier <= 0 {
		problems = append(problems, fmt.Sprintf("items.outlier %g must be > 0", p.Items.Outlier))
	}
	if p.Items.StackScale < 1 {
		problems = append(problems, fmt.Sprintf("items.stackScale %d must be >= 1", p.Items.StackScale))
	}
	if p.Tables.MaxEmptyChance <= 0 || p.Tables.MaxEmptyChance > 1 {
		problems = append(problems, fmt.Sprintf("tables.maxEmptyChance %g must be in (0, 1]", p.Tables.MaxEmptyChance))
	}
	if p.Scale <= 0 {
		problems = append(problems, fmt.Sprintf("scale %g must be > 0", p.Scale))
	}
	if len(problems) == 0 {
		return nil
	}
	err := fmt.Errorf("%s", problems[0])
	for _, s := range problems[1:] {
		err = fmt.Errorf("%v; %s", err, s)
	}
	return fmt.Errorf("rewardpolicy: %v", err)
}
