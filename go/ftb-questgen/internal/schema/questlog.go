// Questlog registry: the objective and reward types of the Questlog target
// (QUESTLOG-PLAN.md Q1/Q2), pinned to infernalstudios/Questlog branch
// stonecutter @ 0631f2e9 (mod.version 3.6.0) via
// testdata/references/questlog-format.md — questlog_reference_test.go fails
// when either side drifts.
//
// The FTB registry in registry.go is untouched: this is a separate slice
// behind separate accessors, so the FTB coverage test and every FTB gate
// keep seeing exactly what they saw before. Names here are the FULL type ids
// (`questlog:item_obtain`, never unprefixed) — Questlog tolerates unprefixed
// forms on load (QuestObjectiveRegistry.create prepends `questlog:`), but
// parsing normalizes to the canonical full id, so the registry never stores
// one. Objective types use the new KindObjective; reward types reuse
// KindReward inside this slice (they never mix with the FTB slice, and the
// full-id names cannot collide with FTB's unprefixed ones in lookups).
//
// Authority note (QUESTLOG-PLAN.md §1): the registry mirrors the mod's
// registry classes — QuestObjectiveRegistry.java (29 types: 3 block, 5
// entity, 3 logic, 5 item, 12 misc, 1 origins) and QuestRewardRegistry.java
// (6 types) — NOT the docs, which omit `and` and `origin` and misname the
// experience reward's `levels` field (see the reference's Drift table).
package schema

// KindObjective is the Questlog objective kind (the Questlog analog of
// KindTask; Questlog calls the quest-level task an objective).
const KindObjective Kind = "objective"

// Questlog shapes. These name JSON forms, not SNBT forms: the Questlog
// target serializes plain JSON, so the `L`/`f` suffix machinery does not
// apply and the FTB shapes stay out of this vocabulary. The registry's job
// for QL2 decode is "field known, required present"; composite shapes are
// as coarse as the schema documents in schemas/questlog/ (which own the
// deep shape checks) need them to be.
const (
	// ShapeRL is a `namespace:path` resource location (lowercase).
	ShapeRL Shape = "rl"
	// ShapeTagOrRL is a registry id or a tag prefixed with `#`.
	ShapeTagOrRL Shape = "tag-or-rl"
	// ShapeItemPredicate is an item predicate: id string / `#tag` /
	// `{id, count?, components?}`.
	ShapeItemPredicate Shape = "item-predicate"
	// ShapeRenderable is an icon: bare item id / `{texture}` / `{item: rl |
	// item-object}` (JsonUtils.getIcon's four accepted forms).
	ShapeRenderable Shape = "renderable"
	// ShapeComponentMatcher is a data-component matching object
	// (`{"minecraft:custom_name": "'Magic Feather'"}`).
	ShapeComponentMatcher Shape = "component-matcher"
	// ShapeObjectiveRef is one nested objective (recursion: `not`).
	ShapeObjectiveRef Shape = "objective-ref"
	// ShapeObjectiveList is a nested objective list (`and`/`or`).
	ShapeObjectiveList Shape = "objective-list"
	// ShapeRewardList is a nested reward list (recursive: `choice`).
	ShapeRewardList Shape = "reward-list"
	// ShapeRewardEntries is the `random` shape: `{weight, reward}` entries.
	ShapeRewardEntries Shape = "reward-entries"
	// ShapeBounds is a visit_position bounds object (six optional numbers).
	ShapeBounds Shape = "bounds"
)

// questlogRegistry is the Questlog type registry, in the reference doc's
// order (which mirrors QuestObjectiveRegistry.java's grouping). Field lists
// are the base display properties plus the type's own fields; requiredness
// is pinned by questlog_reference_test.go's cases.
var questlogRegistry = []Type{
	// ------------------------------------------------------------------
	// Objectives — block (3)
	// ------------------------------------------------------------------
	qlObjective("questlog:block_mine", qlField("block", ShapeTagOrRL, true)),
	qlObjective("questlog:block_place", qlField("block", ShapeTagOrRL, true)),
	qlObjective("questlog:block_interact",
		qlField("block", ShapeTagOrRL, true),
		qlField("item", ShapeTagOrRL, false)),

	// ------------------------------------------------------------------
	// Objectives — entity (5)
	// ------------------------------------------------------------------
	qlObjective("questlog:entity_breed", qlField("entity", ShapeTagOrRL, true)),
	qlObjective("questlog:entity_death", qlField("entity", ShapeTagOrRL, true)),
	qlObjective("questlog:entity_kill", qlField("entity", ShapeTagOrRL, true)),
	qlObjective("questlog:entity_tame", qlField("entity", ShapeTagOrRL, true)),
	qlObjective("questlog:entity_approach",
		qlField("entity", ShapeTagOrRL, true),
		qlField("range", ShapeInt, true),
		qlField("custom_name", ShapeString, false)),

	// ------------------------------------------------------------------
	// Objectives — logic (3): registered in code, absent from the docs
	// ------------------------------------------------------------------
	qlObjective("questlog:and", qlField("objectives", ShapeObjectiveList, true)),
	qlObjective("questlog:or", qlField("objectives", ShapeObjectiveList, true)),
	qlObjective("questlog:not", qlField("objective", ShapeObjectiveRef, true)),

	// ------------------------------------------------------------------
	// Objectives — item (5)
	// ------------------------------------------------------------------
	qlObjective("questlog:item_craft",
		qlField("item", ShapeItemPredicate, true),
		qlField("components", ShapeComponentMatcher, false)),
	qlObjective("questlog:item_drop",
		qlField("item", ShapeItemPredicate, true),
		qlField("components", ShapeComponentMatcher, false)),
	qlObjective("questlog:item_equip",
		qlField("item", ShapeItemPredicate, true),
		qlField("slot", ShapeString, false), // mainhand|offhand|head|chest|legs|feet; enum check is the schema's
		qlField("components", ShapeComponentMatcher, false)),
	qlObjective("questlog:item_obtain",
		qlField("item", ShapeItemPredicate, true),
		qlField("components", ShapeComponentMatcher, false)),
	qlObjective("questlog:item_use",
		qlField("item", ShapeItemPredicate, true),
		qlField("components", ShapeComponentMatcher, false)),

	// ------------------------------------------------------------------
	// Objectives — misc (12)
	// ------------------------------------------------------------------
	qlObjective("questlog:stat",
		qlField("stat", ShapeRL, true),
		qlField("retroactive", ShapeBool, false)),
	qlObjective("questlog:trample"),
	qlObjective("questlog:enchant", // all optional and additive
		qlField("enchantment", ShapeRL, false),
		qlField("level", ShapeInt, false),
		qlField("item", ShapeTagOrRL, false)),
	qlObjective("questlog:effect_added", qlField("effect", ShapeRL, true)),
	qlObjective("questlog:visit_biome", qlField("biome", ShapeTagOrRL, true)),
	qlObjective("questlog:visit_dimension", qlField("dimension", ShapeRL, true)),
	qlObjective("questlog:visit_position", qlField("bounds", ShapeBounds, true)),
	qlObjective("questlog:visit_structure", qlField("structure", ShapeTagOrRL, true)),
	qlObjective("questlog:quest_complete", qlField("quest", ShapeRL, true)),
	qlObjective("questlog:read"),
	qlObjective("questlog:advancement", qlField("advancement", ShapeRL, true)),
	qlObjective("questlog:unobtainable"),

	// ------------------------------------------------------------------
	// Objectives — origins (1): Origins-compat, registered but undocumented
	// ------------------------------------------------------------------
	qlObjective("questlog:origin", qlField("origin", ShapeRL, true)),

	// ------------------------------------------------------------------
	// Rewards (6)
	// ------------------------------------------------------------------
	qlReward("questlog:item",
		qlField("item", ShapeItemRef, true),
		qlField("count", ShapeInt, false)),
	qlReward("questlog:command",
		qlField("command", ShapeString, true),
		qlField("permission_level", ShapeInt, false)),
	qlReward("questlog:experience",
		// DOCS BUG: the docs say `level`, ExperienceReward.java reads
		// `levels` — a documented `level` key is a silent no-op.
		qlField("experience", ShapeInt, true),
		qlField("levels", ShapeBool, false)),
	qlReward("questlog:loot_table", qlField("loot_table", ShapeRL, true)),
	qlReward("questlog:choice",
		qlField("choices", ShapeRewardList, true),
		qlField("pick_count", ShapeInt, false)),
	qlReward("questlog:random",
		qlField("entries", ShapeRewardEntries, true),
		qlField("empty_weight", ShapeFloat, false),
		qlField("roll_count", ShapeInt, false)),
}

// qlObjectiveBase is every objective's optional base (ObjectiveDisplay +
// required_amount, per the reference's Objective Types preamble).
func qlObjectiveBase() []Field {
	return []Field{
		{Name: "required_amount", Shape: ShapeInt},
		{Name: "name", Shape: ShapeString},
		{Name: "icon", Shape: ShapeRenderable},
		{Name: "translatable", Shape: ShapeBool},
	}
}

// qlRewardBase is every reward's optional base (the reference's Base Reward
// Properties).
func qlRewardBase() []Field {
	return []Field{
		{Name: "auto_claim", Shape: ShapeBool},
		{Name: "claim_sound", Shape: ShapeRL},
		{Name: "name", Shape: ShapeString},
		{Name: "icon", Shape: ShapeRenderable},
		{Name: "translatable", Shape: ShapeBool},
	}
}

func qlObjective(name string, extra ...Field) Type {
	return Type{
		Kind:   KindObjective,
		Name:   name,
		Fields: append(qlObjectiveBase(), extra...),
	}
}

func qlReward(name string, extra ...Field) Type {
	return Type{
		Kind:   KindReward,
		Name:   name,
		Fields: append(qlRewardBase(), extra...),
	}
}

func qlField(name string, shape Shape, required bool) Field {
	return Field{Name: name, Shape: shape, Required: required}
}

// QuestlogObjectives returns the registered Questlog objective types in
// registry order.
func QuestlogObjectives() []Type { return qlOfKind(KindObjective) }

// QuestlogRewards returns the registered Questlog reward types in registry
// order.
func QuestlogRewards() []Type { return qlOfKind(KindReward) }

// LookupQuestlog returns the registered Questlog type of the given kind and
// full id.
func LookupQuestlog(kind Kind, name string) (Type, bool) {
	for _, t := range questlogRegistry {
		if t.Kind == kind && t.Name == name {
			return t, true
		}
	}
	return Type{}, false
}

func qlOfKind(kind Kind) []Type {
	var out []Type
	for _, t := range questlogRegistry {
		if t.Kind == kind {
			out = append(out, t)
		}
	}
	return out
}
