<!--
	PINNED REFERENCE COPY (QUESTLOG-PLAN.md Q1) — do not edit this copy.
	Source: skill/references/questlog-format.md. Upstream pin:
	infernalstudios/Questlog branch stonecutter, commit
	0631f2e9bb744b562626d7662902ff267f4fff50 (2026-12-10, mod.version 3.6.0).
	internal/schema's questlog coverage test parses THIS copy and fails when
	the Questlog registry drifts from it — update the registry, then re-copy
	from the skill (with a new pin comment) so the drift is a test failure,
	not a runtime surprise. Same policy as tasks-and-rewards.md (PLAN.md §1,
	§10).
-->
# Questlog Format Reference

Target: **Questlog** (Infernal Studios) `mod.version` **3.6.0**.
Pin: `infernalstudios/Questlog`, branch `stonecutter`, commit `0631f2e9bb744b562626d7662902ff267f4fff50`
(2026-12-10 — the snapshot this reference was written from).

**Authority note.** Where the docs (`docs/questlog/*.mdx`) and the code disagree, the code is
the authority — the format is loaded by `DefinitionUtil.loadFromConfig`,
`QuestObjectiveRegistry`, `QuestRewardRegistry`, `Quest.fromJson` and the display classes.
Every known docs-vs-code drift is recorded in §Drift at the bottom and encoded in
`schemas/questlog/` (draft 2020-12) and `internal/schema`'s Questlog registry.

## File Layout

Quests and chapters are **plain JSON, one file per object**, under the game's config:

```text
config/questlog/
├── chapters/<stem>.json          # one chapter per file
└── quests/<rel-path>.json        # one quest per file, subdirectories allowed
```

- **A quest's id is its file path.** `DefinitionUtil.loadFiles` relativizes against the
  `quests/` directory, strips `.json`, and parses `questlog:<rel-path>` — the namespace is
  always `questlog` for config files. `quests/create/cogwheels.json` → id
  `questlog:create/cogwheels`. The file *is* the id; there are no id fields and no
  signed-long ids anywhere.
- Chapters are addressed the same way (`chapters/main.json` → `questlog:main`, the default
  chapter every quest implicitly belongs to; a quest also in main sets `include_in_main`).
- Files are reloaded live via `/questlog reload`; the in-game editor writes these same files
  (`QuestEditSavePacket` round-trips the documented field set unchanged).
- Files are never re-parsed by the toolchain into a "book" — lint input is this directory.

## Objective Types

Every objective carries the base properties (all optional):

- `required_amount` (int ≥ 1, default 1) — completions needed
- `name` (string) — display name; auto-generated from the type when omitted
- `icon` (Renderable) — details-screen icon
- `translatable` (bool, default false) — whether `name` is a lang key

Field shapes: `rl` = `namespace:path` resource location; `tag` = registry id or `#tag`;
`item` = item id / `#tag` / `{id, count?, components?}`.

### Block Mine (`"questlog:block_mine"`)
```json
{ "type": "questlog:block_mine", "block": "minecraft:stone", "required_amount": 16 }
```
- `block` (tag): required

### Block Place (`"questlog:block_place"`)
```json
{ "type": "questlog:block_place", "block": "#minecraft:saplings", "required_amount": 4 }
```
- `block` (tag): required

### Block Interact (`"questlog:block_interact"`)
```json
{ "type": "questlog:block_interact", "block": "minecraft:lever", "item": "minecraft:stick" }
```
- `block` (tag): required
- `item` (tag): optional — item that must be held when interacting

### Entity Breed (`"questlog:entity_breed"`)
- `entity` (tag): required

### Entity Death (`"questlog:entity_death"`)
- `entity` (tag): required — entity the player must die to

### Entity Kill (`"questlog:entity_kill"`)
- `entity` (tag): required

### Entity Tame (`"questlog:entity_tame"`)
- `entity` (tag): required

### Entity Approach (`"questlog:entity_approach"`)
```json
{ "type": "questlog:entity_approach", "entity": "minecraft:villager",
  "custom_name": "Elder Villager", "range": 5 }
```
- `entity` (tag | `{id, custom_name}`): required
- `range` (number > 0): required — radius in blocks
- `custom_name` (string): optional

### And (`"questlog:and"`)
- `objectives` (objective[]): required, non-empty — completes when every child completes

### Or (`"questlog:or"`)
- `objectives` (objective[]): required, non-empty — completes when any child completes

### Not (`"questlog:not"`)
- `objective` (objective): required — the inverted child; primarily for requirements

### Item Craft (`"questlog:item_craft"`)
- `item` (item): required — also tracks smelting
- `components` (object): optional — data-component matching rules

### Item Drop (`"questlog:item_drop"`)
- `item` (item): required
- `components` (object): optional

### Item Equip (`"questlog:item_equip"`)
- `item` (item): required
- `slot`: optional — `mainhand` | `offhand` | `head` | `chest` | `legs` | `feet`
- `components` (object): optional

### Item Obtain (`"questlog:item_obtain"`)
- `item` (item): required — counts acquisitions through any means (not held inventory)
- `components` (object): optional

### Item Use (`"questlog:item_use"`)
- `item` (item): required
- `components` (object): optional

### Stat (`"questlog:stat"`)
```json
{ "type": "questlog:stat", "stat": "minecraft:mine_block", "required_amount": 100,
  "retroactive": true }
```
- `stat` (rl): required — vanilla or modded stat id; NOT enumerated here (version-dependent,
  the lint's registry cross-check owns existence)
- `retroactive` (bool, default true): false counts the player's total, true counts since the
  quest was created

### Trample (`"questlog:trample"`)
- no type-specific fields — farmland tramples (works with `FarmBlock` subclasses)

### Enchant (`"questlog:enchant"`)
- `enchantment` (rl): optional
- `level` (int ≥ 1, default 1): optional
- `item` (tag): optional
- All optional and additive; none specified tracks any enchant event

### Effect Added (`"questlog:effect_added"`)
- `effect` (rl): required

### Visit Biome (`"questlog:visit_biome"`)
- `biome` (tag): required — tags supported (`#minecraft:is_ocean`)

### Visit Dimension (`"questlog:visit_dimension"`)
- `dimension` (rl): required — no tags

### Visit Position (`"questlog:visit_position"`)
- `bounds` (object): required — `{minX?, minY?, minZ?, maxX?, maxY?, maxZ?}`, all optional
  (default world extrema)

### Visit Structure (`"questlog:visit_structure"`)
- `structure` (tag): required — tags supported (`#minecraft:village`)

### Quest Complete (`"questlog:quest_complete"`)
- `quest` (rl): required — id of the quest that must complete. **This is the progression
  edge**: dependencies live on the successor quest's `requirements`. A cycle here is
  unwinnable and the mod does not warn; lint QL5 hard-errors on it.

### Read (`"questlog:read"`)
- no type-specific fields — completes when the player opens the quest's details

### Advancement (`"questlog:advancement"`)
- `advancement` (rl): required

### Unobtainable (`"questlog:unobtainable"`)
- no type-specific fields — hidden from the GUI, completable only by
  `/questlog progress complete`; used for command-driven or lore quests

### Origin (`"questlog:origin"`)
- `origin` (rl): required — player origin id (Origins mod compat; registered in code but
  absent from the docs)

## Reward Types

Every reward carries the base properties (all optional):

- `auto_claim` (bool, default false) — granted on completion without clicking Collect
- `claim_sound` (rl) — played when claimed
- `name` (string) — display name; auto-generated when omitted
- `icon` (Renderable)
- `translatable` (bool, default false)

### Item (`"questlog:item"`)
```json
{ "type": "questlog:item", "item": "minecraft:diamond", "count": 2 }
```
- `item` (string rl | `{id, count?, components?}`): required — the object form carries
  custom components/enchantments; `count` may also live inside the item object
- `count` (int ≥ 1, default 1)

### Command (`"questlog:command"`)
- `command` (string, `/`-prefixed): required — runs **as the player**, at the player's
  position
- `permission_level` (int 0–4, default 2): optional

### Experience (`"questlog:experience"`)
- `experience` (number ≥ 0): required
- `levels` (bool, default false): optional — grants levels instead of points.
  **This field is `levels`, not `level`** (see Drift).

### Loot Table (`"questlog:loot_table"`)
- `loot_table` (rl): required — context: player as this/killer entity, player position,
  player's world

### Choice (`"questlog:choice"`)
- `choices` (reward[]): required, non-empty — recursive reward list
- `pick_count` (int ≥ 1, default 1)

### Random (`"questlog:random"`)
- `entries` (`{weight (number, default 1), reward}`[]): required, non-empty — recursive
- `empty_weight` (number ≥ 0, default 0)
- `roll_count` (int ≥ 1, default 1) — independent rolls; outcome is persisted at claim time
- This is the target shape for spec `tables:` blocks (one `random` reward per table)

## Quest Fields

One file per quest; only `title` is runtime-required (`Quest.fromJson` tolerates a missing
`description`, but the docs and every upstream example carry one — emit both):

| field | type | notes |
|---|---|---|
| `title` | string | required |
| `description`, `description_completed`, `description_failed` | string / text component / array | rich text; `[text](quest:id)` quest links, `[text](image:ns:path...)` hover images |
| `requirements` | objective[] | gates the quest from appearing; empty/omitted = available immediately |
| `objectives` | objective[] | completion conditions; empty/omitted = completes immediately |
| `failures` | objective[] | any completed failure fails the quest |
| `rewards` | reward[] | |
| `sort_order` | int | list order; ties break on title, then id. `order` is a legacy alias still honoured by `DefinitionUtil` — do not emit |
| `icon` | Renderable | |
| `translatable` | bool | |
| `chapter` | rl | default `questlog:main` |
| `include_in_main` | bool | also list the quest in the main chapter |
| `hidden` | bool | `hide_when_completed` keeps it visible until rewards are collected |
| `repeatable`, `global` | bool | read by `Quest.fromJson`, absent from the docs (see Drift) |
| `toast_on_unlock`, `toast_on_complete` | bool (default true) | |
| `show_popup_on_unlock` | bool (default false) | |
| `completed_sound`, `triggered_sound` | rl | |
| `badge` | object | `{texture, u, v, width, height, texture_width, texture_height, frames, frame_time}` |
| UI fields | | `disable_details_button`, `details_open_by_default`, `background_texture`, `right_panel_texture`, `peripheral_texture`, `overlay` (+ `_width/_height/_x_offset/_y_offset`), `left_panel_width` (275), `right_panel_width` (170), `panel_height` (166), `left/right_panel_x/y_offset`, `back_button_text`, `collect_button_text`, `uncollected_text`, `collected_text` |
| palette fields | hex `#RRGGBB` | `text_color`, `completed_text_color`, `hovered_text_color`, `title_color`, `progress_text_color` |

Renderable (pin: `JsonUtils.getIcon`): a **bare item-id string**, `{texture: "<path>"}`, or
`{item: <rl | {id, count?, components?}>}` — the docs describe only the two object forms.

## Chapter Fields

One file per chapter under `chapters/`; no field is required (the mod's own generated
`main.json` carries only `icon`, `default_chapter`, `hidden`):

| field | type | notes |
|---|---|---|
| `name` | string | omitted → translatable default `questlog.chapter.<namespace>.<path>` |
| `translatable` | bool | |
| `icon` | Renderable | |
| `order` | int | tab order, lower first; `sort_order` is an alias `DefinitionUtil` honours — do not emit |
| `default_chapter` | bool | the main chapter; sorts first |
| `hidden` | bool | |
| `hide_when_empty` | bool | tab hidden until it holds a visible quest |

Chapter ordering is fixed by `DefinitionUtil.getCachedChapterKeys`: `questlog:main` first,
then `order`, then id.

## Drift (docs vs code, pinned at `0631f2e9`)

| # | docs say | code does | consequence |
|---|---|---|---|
| 1 | `level` on `questlog:experience` | reads **`levels`** (`ExperienceReward.java`) | the documented name is a silent no-op; emit/accept `levels` only |
| 2 | no `and` objective | registered (`QuestObjectiveRegistry.java`) | valid objective type |
| 3 | no `origin` objective | registered (Origins compat) | valid objective type; lint may warn when the pack lacks Origins |
| 4 | no `repeatable`/`global` quest flags | read by `Quest.fromJson` | valid quest fields |
| 5 | `icon` = Texture \| Item object | bare item-id string and item-object forms also valid (`JsonUtils.getIcon`) | accept all four forms |
| 6 | types must be fully qualified | unprefixed `type` ids get `questlog:` prepended (`QuestObjectiveRegistry.create`) | normalize to canonical full ids when parsing |
