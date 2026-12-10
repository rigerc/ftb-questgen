package schema

// The registry, mirroring the pinned reference copy
// testdata/references/tasks-and-rewards.md (skill/references/
// tasks-and-rewards.md). Each entry names the file's section; field
// requiredness is the reference's field list — a field the example shows but
// the prose lists as a semantic ("total items required" is the task's own
// `count`) stays required only when the type cannot load without it or the
// spec authors cannot mean anything else by omitting it. Deltas from the
// reference are commented inline.
//
// Task `count` serialises as a long (the reference writes `count: 8L`);
// reward `count` serialises as a plain int (`count: 16`) — the suffix is the
// emitter's business, the shape names here say which.
var registry = []Type{
	// ------------------------------------------------------------------
	// Task Types (12 sections)
	// ------------------------------------------------------------------
	{
		Kind: KindTask, Name: "item",
		// `item`: object with `id`, optional `count` and `components`;
		// `count` (long): total items required; `consume_items` (bool).
		// Delta: `components` inside the item object is not modelled yet
		// (M4 emits id + count only); the item's own `count` is part of
		// ShapeItem. The reference's example carries both counts; only the
		// item object is required (`count`/`consume_items` optional).
		Fields: []Field{
			{Name: "item", Shape: ShapeItem, Required: true},
			{Name: "count", Shape: ShapeLong},
			{Name: "consume_items", Shape: ShapeBool},
		},
	},
	{
		// Delta: the reference says the label goes via `task.<ID>.title` in
		// the lang file — that path is gone from the current format (PLAN.md
		// §1.3: TranslationKey is a closed set without task keys; task
		// titles are inline fields). Modelled as an optional inline title.
		Kind: KindTask, Name: "checkmark",
		Fields: []Field{
			{Name: "title", Shape: ShapeString},
		},
	},
	{
		Kind: KindTask, Name: "kill",
		Fields: []Field{
			{Name: "entity", Shape: ShapeString, Required: true},
			{Name: "value", Shape: ShapeLong, Required: true},
		},
	},
	{
		Kind: KindTask, Name: "location",
		Fields: []Field{
			{Name: "dimension", Shape: ShapeString, Required: true},
			{Name: "position", Shape: ShapeTriple, Required: true},
			{Name: "radius", Shape: ShapeLong, Required: true},
		},
	},
	{
		Kind: KindTask, Name: "advancement",
		Fields: []Field{
			{Name: "advancement", Shape: ShapeString, Required: true},
		},
	},
	{
		Kind: KindTask, Name: "dimension",
		Fields: []Field{
			{Name: "dimension", Shape: ShapeString, Required: true},
		},
	},
	{
		// The reference's example writes `value: 100000` — plain int here.
		Kind: KindTask, Name: "stat",
		Fields: []Field{
			{Name: "stat", Shape: ShapeString, Required: true},
			{Name: "value", Shape: ShapeInt, Required: true},
		},
	},
	{
		Kind: KindTask, Name: "biome",
		Fields: []Field{
			{Name: "biome", Shape: ShapeString, Required: true},
		},
	},
	{
		Kind: KindTask, Name: "structure",
		Fields: []Field{
			{Name: "structure", Shape: ShapeString, Required: true},
		},
	},
	{
		// Registered because a spec may author it, but gates R20 (M6, PLAN
		// §1.7, server-verified) flags it HARD on a finished book: FTB
		// silently rewrites `stage` tasks to `type: "custom"` and the quest
		// can never complete. Never generate one.
		Kind: KindTask, Name: "stage",
		Fields: []Field{
			{Name: "stage", Shape: ShapeString, Required: true},
		},
	},
	{
		Kind: KindTask, Name: "fluid",
		Fields: []Field{
			{Name: "fluid", Shape: ShapeString, Required: true},
			{Name: "amount", Shape: ShapeLong, Required: true},
		},
	},
	{
		Kind: KindTask, Name: "energy",
		Fields: []Field{
			{Name: "value", Shape: ShapeLong, Required: true},
		},
	},

	// ------------------------------------------------------------------
	// Reward Types (12 sections). `type` values are unprefixed — the
	// reference's IMPORTANT note.
	// ------------------------------------------------------------------
	{
		// Item rewards carry `count` / `random_bonus` / object-form items
		// (PLAN.md §7 M4 row); the item field is string-or-object
		// (ShapeItemRef).
		Kind: KindReward, Name: "item",
		Fields: []Field{
			{Name: "item", Shape: ShapeItemRef, Required: true},
			{Name: "count", Shape: ShapeInt},
			{Name: "random_bonus", Shape: ShapeInt},
		},
	},
	{
		Kind: KindReward, Name: "xp",
		Fields: []Field{
			{Name: "xp", Shape: ShapeInt, Required: true},
		},
	},
	{
		Kind: KindReward, Name: "xp_levels",
		Fields: []Field{
			{Name: "xp_levels", Shape: ShapeInt, Required: true},
		},
	},
	{
		// `command` and `custom` are never GENERATED (PLAN.md §8) — humans
		// may author them in a reviewed spec.
		Kind: KindReward, Name: "command",
		Fields: []Field{
			{Name: "command", Shape: ShapeString, Required: true},
			{Name: "permission_level", Shape: ShapeInt},
		},
	},
	// Choice / all_table / random / loot are table-backed: the spec names a
	// table (`table`) and the emitter resolves it to the table id's signed
	// long (`table_id: <n>L` — the game's reference form, PLAN.md §6.13).
	// `exclude_from_claim_all` is the field the FUQ library writes on
	// `random` rewards; modelled as an optional pass-through on the
	// table-backed four.
	{
		// Player chooses one item from a reward table, given in full count.
		Kind: KindReward, Name: "choice",
		Fields: []Field{
			{Name: "table", Shape: ShapeTable, Required: true},
			{Name: "exclude_from_claim_all", Shape: ShapeBool},
		},
	},
	{
		// Gives ALL items from a reward table at full count.
		Kind: KindReward, Name: "all_table",
		Fields: []Field{
			{Name: "table", Shape: ShapeTable, Required: true},
			{Name: "exclude_from_claim_all", Shape: ShapeBool},
		},
	},
	{
		// Picks one random entry; always guarantees an item even if empty
		// weight > 0.
		Kind: KindReward, Name: "random",
		Fields: []Field{
			{Name: "table", Shape: ShapeTable, Required: true},
			{Name: "exclude_from_claim_all", Shape: ShapeBool},
		},
	},
	{
		// Standard loot — chance to get item OR nothing (empty weight).
		Kind: KindReward, Name: "loot",
		Fields: []Field{
			{Name: "table", Shape: ShapeTable, Required: true},
			{Name: "exclude_from_claim_all", Shape: ShapeBool},
		},
	},
	{
		// Only grants the specified advancement, not prerequisites.
		Kind: KindReward, Name: "advancement",
		Fields: []Field{
			{Name: "advancement", Shape: ShapeString, Required: true},
		},
	},
	{
		Kind: KindReward, Name: "toast",
		Fields: []Field{
			{Name: "description", Shape: ShapeString, Required: true},
		},
	},
	{
		Kind: KindReward, Name: "stage",
		Fields: []Field{
			{Name: "stage", Shape: ShapeString, Required: true},
			{Name: "add", Shape: ShapeBool},
		},
	},
	{
		// Does nothing alone — pair with KubeJS (FTBQuestsEvents.customReward).
		Kind: KindReward, Name: "custom",
		Fields: nil,
	},
}
