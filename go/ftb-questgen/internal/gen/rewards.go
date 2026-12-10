package gen

// Rewards (the ftb-ques-4vq.5 scope, PLAN.md §8 Reward assignment):
//
//   - item rewards are proposed from the pack scan — the mod's own items
//     are the pool. Selection is deterministic (§8): the finale tier
//     (the deepest selected quests) each reward their own headline item;
//     every fourth quest in document order picks a pool item in
//     rotation. Counts are policy-capped.
//   - the XP fallback curve: a quest that ends with no rewards gets one
//     xp reward = base + perChapter × chapterIndex (+ perDepth × depth;
//     perDepth defaults to 0) — AAG's fallback rule. Quests that received
//     (or carry authored) rewards are never augmented.
//   - reward tables and table-backed rewards are NEVER generated (§8);
//     command and custom are never generated (§8).
//   - Scale is the build-time generosity post-pass: xp/xp_levels amounts
//     and item reward counts scale by the multiplier, floored at 1;
//     random_bonus never scales (§8 Reward scale). The goldens re-emit
//     one spec at three scales and diff the bytes — the diff may only
//     touch scaled amounts.

import (
	"fmt"
	"math"
	"sort"

	"ftb-questgen/internal/rewardpolicy"

	"ftb-questgen/internal/schema"
	"ftb-questgen/internal/spec"
)

// RewardPolicy is the generator's reward policy (§8/§9 defaults).
type RewardPolicy struct {
	// XPBase is the fallback curve's base (AAG's 50, §9's default).
	XPBase int
	// XPPerChapter is the per-chapter increment (AAG's 25, §9's
	// default). chapterIndex is the chapter's 0-based position in the
	// generated spec — 0 for the single chapter generate emits.
	XPPerChapter int
	// XPPerDepth is the per-dependency-depth increment (§9's optional
	// term; default 0).
	XPPerDepth int
	// ItemRewardCap caps a proposed item reward's count.
	ItemRewardCap int
}

// DefaultRewardPolicy is §8/§9's curve, read from internal/rewardpolicy's
// defaults (4vq.6: one policy source — balance's expected XP and the
// generator's fallback xp are the same numbers by construction). The
// item-reward cap is generation-specific and stays local.
func DefaultRewardPolicy() RewardPolicy {
	c := rewardpolicy.Default().XP
	return RewardPolicy{
		XPBase:        int(c.Base),
		XPPerChapter:  int(c.PerChapter),
		XPPerDepth:    int(c.PerDepth),
		ItemRewardCap: 4,
	}
}

// assignRewards fills each quest's rewards: item rewards per policy,
// then the XP fallback for quests that end with none. questDepths maps
// quest ids to graph depth; modQuestItems lists the selected mod items
// (the reward pool, sorted).
func (g *generator) assignRewards(quests []*spec.Quest, items []string) {
	policy := g.opts.Rewards
	if policy.XPBase == 0 && policy.XPPerChapter == 0 && policy.ItemRewardCap == 0 {
		policy = DefaultRewardPolicy()
	}
	pool := g.rewardPool(items)
	maxDepth := -1
	for _, item := range items {
		if g.isModItem(item) && g.depth[item] > maxDepth {
			maxDepth = g.depth[item]
		}
	}
	for i, q := range quests {
		item := items[i] // quests and items are index-aligned (assemble)
		if g.isModItem(item) && g.items[item] {
			switch {
			case g.depth[item] == maxDepth && maxDepth > 0:
				// Finale tier: the quest rewards its own headline item.
				q.Rewards = append(q.Rewards, itemReward(item, 1))
			case i%4 == 3 && len(pool) > 0:
				// Sprinkle: every fourth quest rotates through the pool.
				count := int64(2 + i/4%2)
				if count > int64(policy.ItemRewardCap) {
					count = int64(policy.ItemRewardCap)
				}
				q.Rewards = append(q.Rewards, itemReward(pool[(i/4)%len(pool)], count))
			}
		}
		if len(q.Rewards) == 0 {
			// XP fallback (§8): base + perChapter × chapterIndex +
			// perDepth × depth. chapterIndex is 0 — generate emits one
			// chapter, the first of the module's generated line.
			xp := int64(policy.XPBase + policy.XPPerChapter*0 + policy.XPPerDepth*g.depth[item])
			q.Rewards = append(q.Rewards, xpReward(xp))
		}
	}
}

// rewardPool is the item-reward pool: the selected mod's own items with
// existence evidence, sorted (byte order — §8: "Selection is
// deterministic in registry-name byte order").
func (g *generator) rewardPool(items []string) []string {
	var pool []string
	for _, item := range items {
		if g.isModItem(item) && g.items[item] {
			pool = append(pool, item)
		}
	}
	sort.Strings(pool)
	return pool
}

// -----------------------------------------------------------------------
// spec object builders. Fields are appended sorted by name (the decode's
// canonical order), so Encode → Decode round-trips byte-stably.

func xpReward(amount int64) *spec.Object {
	return &spec.Object{
		Kind:   schema.KindReward,
		Type:   "xp",
		Fields: []spec.Field{{Name: "xp", Value: spec.Int(amount)}},
	}
}

func itemReward(itemID string, count int64) *spec.Object {
	fields := []spec.Field{{Name: "item", Value: spec.String(itemID)}}
	if count > 1 {
		fields = append(fields, spec.Field{Name: "count", Value: spec.Int(count)})
	}
	sortFields(fields)
	return &spec.Object{Kind: schema.KindReward, Type: "item", Fields: fields}
}

func itemTask(itemID string, count int64, observe bool) *spec.Object {
	one := int64(1)
	fields := []spec.Field{
		// The reference's item-task shape: the item object carries the
		// stack ({id, count: 1}) and the task-level `count` (long) is the
		// total required — the recipe's result count here.
		{Name: "count", Value: spec.Int(count)},
		{Name: "item", Value: &spec.Item{ID: itemID, Count: &one}},
	}
	if observe {
		fields = append(fields, spec.Field{Name: "consume_items", Value: spec.Bool(false)})
	}
	sortFields(fields)
	return &spec.Object{Kind: schema.KindTask, Type: "item", Fields: fields}
}

// sortFields orders an object's fields by name (the decode's canonical
// order), so hand-built objects round-trip Encode → Decode stably.
func sortFields(fields []spec.Field) {
	sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
}

func checkmarkTask() *spec.Object {
	return &spec.Object{Kind: schema.KindTask, Type: "checkmark"}
}

// -----------------------------------------------------------------------
// Scale — the generosity post-pass (§8 Reward scale).

// Scale multiplies every scalable reward amount in sp by mult: xp and
// xp_levels amounts, and quest item rewards' counts — floored at 1;
// random_bonus never scales; table entries (authored content) are not
// generated and not scaled. It returns the number of values scaled.
// mult must be positive; standard is 1 (a no-op by value).
func Scale(sp *spec.Spec, mult float64) (int, error) {
	if !(mult > 0) {
		return 0, fmt.Errorf("gen: scale multiplier must be positive, got %g", mult)
	}
	if mult == 1 {
		return 0, nil
	}
	n := 0
	for _, c := range sp.Chapters {
		for _, q := range c.Quests {
			for _, r := range q.Rewards {
				switch r.Type {
				case "xp":
					if scaleField(r, "xp", mult) {
						n++
					}
				case "xp_levels":
					if scaleField(r, "xp_levels", mult) {
						n++
					}
				case "item":
					if scaleField(r, "count", mult) {
						n++
					}
				}
			}
		}
	}
	return n, nil
}

// scaleField scales one integer field in place: floor(v × mult), floored
// at 1 (§8: "floored at 1"). Absent or non-integer fields are skipped.
func scaleField(o *spec.Object, name string, mult float64) bool {
	f, ok := o.Field(name)
	if !ok {
		return false
	}
	v, isInt := f.Value.(spec.Int)
	if !isInt {
		return false
	}
	scaled := int64(math.Floor(float64(v) * mult))
	if scaled < 1 {
		scaled = 1
	}
	f.Value = spec.Int(scaled)
	for i := range o.Fields {
		if o.Fields[i].Name == name {
			o.Fields[i] = f
			break
		}
	}
	return true
}
