package rewardpolicy

import (
	"fmt"
	"sort"

	"ftb-questgen/internal/schema"
	"ftb-questgen/internal/spec"
)

// ApplyScale is the generator's build-time reward post-pass (PLAN.md §8
// "Reward scale"): it scales `xp`/`xp_levels` amounts and item reward
// `count`s by mult, floored at 1 — a quest's generosity is a build knob,
// not baked into the reviewed spec. Item `random_bonus` is never scaled
// (it is a bonus roll size, not an amount). A quest with authored rewards
// is scaled just like a generated one; the spec itself stays untouched on
// disk because the caller re-decodes per build.
//
// This is the same object balance reads (Policy.Scale), so a book built at
// scale s balances clean under --policy {"scale": s} — the 4vq.6 symmetry.
func ApplyScale(sp *spec.Spec, mult float64) error {
	if mult <= 0 {
		return fmt.Errorf("rewardpolicy: scale multiplier %g must be > 0", mult)
	}
	if mult == 1 {
		return nil
	}
	for _, ch := range sp.Chapters {
		scaleQuests(ch.Quests, mult)
		for _, t := range ch.Tables {
			scaleRewards(t.Rewards, mult)
		}
	}
	for _, t := range sp.Tables {
		scaleRewards(t.Rewards, mult)
	}
	return nil
}

func scaleQuests(qs []*spec.Quest, mult float64) {
	for _, q := range qs {
		scaleRewards(q.Rewards, mult)
		for _, t := range q.Tables {
			scaleRewards(t.Rewards, mult)
		}
	}
}

func scaleRewards(rewards []*spec.Object, mult float64) {
	for _, o := range rewards {
		if o.Kind != schema.KindReward {
			continue
		}
		switch o.Type {
		case "xp":
			scaleAmount(o, "xp", mult)
		case "xp_levels":
			scaleAmount(o, "xp_levels", mult)
		case "item":
			// `count` scales, floored at 1; `random_bonus` never scales.
			if _, cp, ok := o.ItemOf(); ok && cp != nil {
				*cp = scaleCount(*cp, mult)
			}
			// The standalone `count` field (the registry's optional int
			// alongside the item ref) scales too.
			scaleAmount(o, "count", mult)
		}
	}
}

// scaleAmount scales one named integer field in place, floored at 1.
func scaleAmount(o *spec.Object, name string, mult float64) {
	f, ok := o.Field(name)
	if !ok {
		return
	}
	v, ok := f.Value.(spec.Int)
	if !ok {
		return
	}
	scaled := spec.Int(scaleCount(int64(v), mult))
	for i := range o.Fields {
		if o.Fields[i].Name == name {
			o.Fields[i].Value = scaled
		}
	}
}

// scaleCount floors at 1: a lean build never drops a reward to zero —
// PLAN.md §8 ("floored at 1").
func scaleCount(v int64, mult float64) int64 {
	s := float64(v) * mult
	if s < 1 {
		return 1
	}
	return int64(s)
}

// SortFields re-sorts an object's fields after an in-place edit; exported
// for the emitter's post-scale rebuilds. Fields are kept sorted by name
// everywhere else, so this is a safety net, not a requirement.
func SortFields(fields []spec.Field) {
	sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
}
