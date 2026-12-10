# ftb-questgen — Questlog support plan

Status: **landed (QL1–QL6)** · extends [PLAN.md](PLAN.md) (M0–M9) and [QUESTLINE-PLAN.md](QUESTLINE-PLAN.md)
(M10–M16) · target: **Questlog** (Infernal Studios) for MC **1.20.1** and **1.21.1** · hosts:
Linux, macOS, Windows

This plan adds a second *emission target* to the tool. Everything upstream of the target —
pack scan, knowledge, progression graph, draft specs, review workflow — stays unchanged; the
Questlog work starts where the spec becomes output.

## 0. Why, and what Questlog is

Questlog is a config-driven quest mod whose data model is nothing like FTB Quests':

| | FTB Quests (current target) | Questlog |
|---|---|---|
| storage | one SNBT book, `chapters/*.snbt` + `data.snbt` | one JSON file **per quest** in `config/questlog/quests/`, one per chapter in `config/questlog/chapters/` |
| ids | 16-hex signed longs minted by us (`internal/ids`) | **the filename**: `quests/<rel-path>.json` → id `questlog:<rel-path>` (`DefinitionUtil.loadFiles` always applies the `questlog` namespace) |
| progression | explicit `dependencies` arrays, arrow layout | `requirements: [{ type: "questlog:quest_complete", quest: "<id>" }]` on the *successor* quest |
| layout | x/y geometry, shapes, sizes, image blocks | a list: `sort_order`, then title-alphabetical (`DefinitionUtil.getCachedQuestKeys`) |
| tasks | 12 inventory/event task types, checked against inventory | 29 **objective types** (`QuestObjectiveRegistry.java`; the docs list only 27 of them), event- and stat-tracked serverside (`required_amount` per objective) |
| text | inline or `lang/*.snbt` per format line | inline in the JSON (`translatable: false` default), optional rich text (`[text](quest:id)` links) |
| chapters | arbitrary many, ids in `data.snbt`, groups | `chapters/*.json` with `order`, `default_chapter`; every quest also implicitly belongs to `questlog:main` |
| deployment | merge into a live book, verify via `GET /quests` | drop files in `config/questlog/`, `/questlog reload` |
| versions | pinned pair | **the same pair** — Questlog 3.6.0 stonecutter matrix is exactly 1.20.1 (fabric/forge) and 1.21.1 (fabric/neoforge), so no new MC-version bookkeeping |

The important consequence: **the hardest parts of FTB support are absent here.** No signed-long
id discipline (rule 1) — the id is the path, and a wrong "id" is just a missing file. No merge,
no restamp, no layout geometry gate, no lang split between format lines. What *is* hard is the
type mapping (FTB/task vocabulary → Questlog objective vocabulary is lossy in both directions)
and dependency integrity: `quest_complete` cycles silently dead-lock a quest line, and nothing
in Questlog warns.

**Why add it:** the tool's value is scan → graph → spec → *emit + gate*. The scan, graph, spec
and gate machinery is target-agnostic; a second target doubles the reach (pack authors using
Questlog for checklist-style questlines, or alongside FTB) for a fraction of a Phase-1-sized
effort, and forces the per-target refactor QUESTLINE-PLAN §5.6 already anticipated
("capability matrix is per-target data in `internal/schema`").

## 1. Decisions

| Area | Decision |
|---|---|
| Pin | **Questlog 3.6.0** — the source zip in this repo's discussion (`Questlog-stonecutter.zip`); when landing the plan, pin the upstream GitHub commit hash in the reference doc like PLAN §1 does for FTB tags |
| Reference doc | `skill/references/questlog-format.md` (new), mirroring `docs/questlog/*.mdx` + `examples/questlog/` from the source, copied into `testdata/references/` with a pin comment — same pattern as `tasks-and-references.md` |
| Spec vocabulary | spec gains a `target: ftb \| questlog` marker (default `ftb`); **specs are authored in the target's own vocabulary** — a Questlog spec carries `questlog:item_obtain`, not FTB `item`. The spec is the reviewable artifact (PLAN §6.12); a translator behind the reviewer's back would make review a lie |
| Schema registry | `internal/schema` becomes per-target: the FTB registry stays byte-for-byte as-is behind `Registry("ftb")`; a new `Registry("questlog")` holds objective + reward types. `spec.Decode` picks by marker; `schema` gains no Questlog shapes beyond what JSON needs (plain JSON scalars, no `L`/`f` suffix problems at all) |
| Emission | new `internal/emit/questlog.go` beside the SNBT writer; `build --target questlog` writes `<out>/quests/**.json` + `<out>/chapters/**.json` |
| Ids | spec-local quest ids map deterministically to file paths under `quests/` (§3); the qid scheme, `internal/ids` and the module block are **not used** for Questlog targets |
| Dependencies | spec `dependencies` → successor-side `requirements` with `quest_complete`; cycles are a hard gate finding (§5) |
| Lint | `lint --target questlog` with a new QL1–QL10 gate set (§5); the R-gates stay FTB-only |
| Schema engine | **`github.com/santhosh-tekuri/jsonschema/v6`** (draft 2020-12) is the QL2 engine — the second vetted dependency after `gopkg.in/yaml.v3`; schema documents live in `schemas/questlog/` and are pinned against the mod's source, with QL1/QL3–QL10 hand-rolled above them (§5, `schemas/questlog/README.md`) |
| Deploy | `--out` always points at a **staging directory**; AGENTS.md's "do not touch live Minecraft instances" holds — copying `staging/questlog/` into an instance's `config/` is a human step the docs describe |
| Dependencies (Go) | none. Questlog files are plain JSON; stdlib `encoding/json` with a canonical writer suffices. No new dep |

## 2. Architecture deltas

```text
go/ftb-questgen/
├── internal/schema/     registry gains Target field + Registry(target); FTB registry untouched
├── internal/spec/       Target field, per-target decode/validate dispatch
├── internal/emit/       + questlog.go, jsonw.go (canonical JSON writer)
├── internal/gates/      + questlog.go (QL gates), wired by target in lint
├── schemas/questlog/    JSON Schema (2020-12) per file kind, validated by santhosh-tekuri/jsonschema/v6
├── internal/qid/        unchanged; build asserts qid is never invoked on a questlog target
└── testdata/
    ├── references/      + questlog-format.md (pinned copy)
    ├── specs/questlog/  decode/validation fixtures
    └── questlog/        golden emission fixtures + broken-quest fixtures for QL gates
```

CLI deltas are minimal: `build --target ftb|questlog` (default `ftb`), `lint --target`, and
`spec check --target`. `generate` needs no change in Q1–Q6; Questlog-target generation from
the graph is Q7 (§6). `merge`, `layout`, `balance`, `verify` are FTB-only and say so when
handed Questlog output.

## 3. Quest identity and file layout

Questlog's config loader gives us one real decision. `DefinitionUtil.loadFiles` walks
`config/questlog/quests/` recursively; the quest id is `questlog:` + relative path sans
`.json`. Subdirectories are the only grouping mechanism. Decision:

```text
config/questlog/
├── chapters/<stem>.json                 # chapter per spec chapter, stem = spec chapter Filename
└── quests/<chapter-stem>/<quest-id>.json   # e.g. quests/create/cogwheels.json → questlog:create/cogwheels
```

- ids stay stable and readable: `questlog:create/cogwheels`; spec-local ids need no mangling
  (they already satisfy Questlog's path charset `[a-z0-9_./-]`; the decoder enforces it).
- chapter ↔ directory is 1:1, so `/questlog open <quest>` and quest links stay navigable, and
  removing one spec chapter is a clean directory delete.
- QL1 enforces filename ↔ id agreement (the file *is* the id) and rejects uppercase /
  collisions — the case-insensitive filesystem collision rule (AGENTS.md #4) applies
  verbatim to quest file names.
- `sort_order`: emitted from spec chapter Number × 1000 + quest document position (deterministic,
  leaves room for hand-authored inserts), or authored explicitly; title-alphabetical tiebreak
  makes duplicates harmless but non-deterministic-looking, so QL8 warns on duplicate
  (chapter, sort_order) pairs.

## 4. Type mapping (the translation table)

The mapping lives in `internal/schema/questlog.go` as the registry itself — not a runtime
translator — because specs are authored per-target. The table below is the authoring guide and
the reference test's input; it maps FTB vocabulary (what the graph/gen machinery reasons in)
to the Questlog type a spec for that node should carry.

### Objectives (from FTB task types)

| FTB task | Questlog objective | notes |
|---|---|---|
| `item` | `questlog:item_obtain` | `count` → `required_amount`; consumeless |
| `craft` | `questlog:item_craft` | also tracks smelting; FTB's ` OPTIONAL=false` analog: none |
| `break` | `questlog:block_mine` | block or `#tag` supported |
| `place_block` | `questlog:block_place` | |
| `use_item` / `interaction` | `questlog:item_use` / `questlog:block_interact` | block_interact also takes an optional held `item` |
| `kill` | `questlog:entity_kill` | entity or `#tag` |
| `breed` | `questlog:entity_breed` | |
| `tame` | `questlog:entity_tame` | |
| `advancement` | `questlog:advancement` | direct |
| `stat` | `questlog:stat` | `value` → `required_amount`; note Questlog's `retroactive` flag |
| `biome` | `questlog:visit_biome` | |
| `dimension` | `questlog:visit_dimension` | |
| `location` | `questlog:visit_position` | `position`+`radius` → `bounds` box |
| `structure` | `questlog:visit_structure` | |
| `checkmark` / `observation` | `questlog:unobtainable` | completed only via `/questlog progress complete`; spec comment says so |
| `xp` | — | no "grant XP to player" objective; use `questlog:command` reward-side or a stat objective (`minecraft:player_kills`-style only) |
| `stage` | — | no GameStages integration; map the *gate* to `quest_complete` on a trigger quest, or `questlog:command` in a reward chain |
| `energy`/`fluid`/`item_fluid`-family | — | no analogs; spec author picks nearest obtain/craft/use, or a checkmark |

### Questlog-only objectives a spec may author directly

`questlog:entity_death`, `questlog:item_drop`, `questlog:item_equip` (with `slot`),
`questlog:effect_added`, `questlog:enchant` (enchantment/level/item), `questlog:trample`,
`questlog:entity_approach` (range, custom_name), `questlog:read`, `questlog:and`,
`questlog:or`, `questlog:not`, `questlog:quest_complete`, `questlog:unobtainable`,
`questlog:origin` (Origins compat), plus component-matching forms
(`item_obtain` with `components`, e.g. a named item). The FTB registry has no types for these;
they are Questlog-only spec vocabulary, and the gen machinery learns them in Q7 at the earliest.
(`and` and `origin` are absent from the docs but registered in `QuestObjectiveRegistry.java`
— the reference doc quotes the registry class, not the docs, as authority.)

### Rewards (from FTB reward types)

| FTB reward | Questlog reward | notes |
|---|---|---|
| `item` | `questlog:item` | `count`; item-object form with components supported on both sides |
| `xp` | `questlog:experience` | **`levels: true`** for level-mode — the docs say `level`, the code reads `levels` (`ExperienceReward.java`); emitting the documented name is a silent no-op, so the schema rejects it |
| `command` | `questlog:command` | Questlog runs it *as the player*; `permission_level` default 2 |
| `loot_table` | `questlog:loot_table` | direct |
| `choice` | `questlog:choice` | `pick_count` |
| `random`-bonus / reward tables | `questlog:random` | weighted entries + `empty_weight`; spec `tables:` blocks map entry-by-entry, one `random` reward per table |
| `stage` | `questlog:command` | e.g. `/stage add @s <stage>` |
| `advancement`-grant / `toast` | — | Questlog has its own toast/popup config per quest (`toast_on_unlock`, `show_popup_on_unlock`) — spec quest-level flags, not rewards |

### Quest-level fields the emitter sets or passes through

`title` (required — templated from the first item objective's item name when omitted, same
rule as FTB build), `description` (spec prose lines; `TODO:<key>` residue flagged by QL9),
`icon` (`{item: "<id>"}` from spec Icon; or `{texture: ...}`), `sort_order`, `chapter`
(stem; `include_in_main` for the "also in main chapter" case), `hidden`/`hide_when_completed`
(unobtainable/lore quests), `toast_on_complete`, `badge` (emitted only when authored).

Chapter files: `name`, `icon`, `order` (spec chapter Number), `default_chapter: true` on the
first, `hide_when_empty` on chapters that gate later.

**Lossy by design.** FTB layout (x/y/shape/size), chapter art, dependency arrows as visual
objects, and per-task subtitles have no Questlog meaning and are *dropped*, not approximated —
the same deliberate-cut discipline as `questgen-slim-plan.md`. A spec carrying layout fields
and `target: questlog` fails decode (unknown keys are errors, PLAN §6.7) with a pointer at the
target marker.

## 5. Gates (QL1–QL10, `internal/gates/questlog.go`)

Deterministic, offline, JSON-file based. `lint --target questlog <staging-dir>`:

| # | check |
|---|---|
| QL1 | file/id sanity: `[a-z0-9_./-]` paths, no case collisions, no `.json` left in ids, chapter refs in `chapter` resolve to `chapters/` files |
| QL2 | objective/reward types exist in the Questlog registry; required fields present; unknown fields error (spec-first strictness; Questlog itself would ignore them). **Engine: the pinned draft-2020-12 schemas in `schemas/questlog/`, validated with `github.com/santhosh-tekuri/jsonschema/v6`** — the structured `ValidationError` cause tree becomes findings with json-pointer provenance; QL1/QL3–QL10 stay hand-rolled (see `schemas/questlog/README.md`) |
| QL3 | every `quest_complete` / rich-text `quest:` link resolves to an emitted quest file — dangling refs are hard errors, not missing quests on load. Landed: rich-text `image:` links are validated too — hover (`ns:path`), static bounds (`:width:height`) and animated (`:frames:frame_time`) forms; a malformed target is a WARN (display-only, the quest still loads) naming the quest file and pointer, while a dangling `quest:` link stays hard; fixture `testdata/questlog-lint/ql3-links` |
| QL4 | item ids referenced anywhere exist in the pack manifest (`--items`), reusing the M7 manifest, closing the registry-reference hole offline |
| QL5 | **cycle detection** over the `quest_complete` requirement graph — a cycle is unwinnable and Questlog will not warn; hard exit 3 |
| QL6 | reachability: quests unreachable from the (cycle-free) roots are reported; unobtainable/lore quests are whitelisted via their spec marker |
| QL7 | `required_amount` ≥ 1 on every objective; `required_amount` defaults to 1 when omitted (explicit > implicit for authored files) |
| QL8 | duplicate (chapter, sort_order) pairs and duplicate titles in one chapter — WARN (deterministic output still holds) |
| QL9 | `TODO:` residue in any text field — same semantics as R9 |
| QL10 | reward command sanity: `/`-prefixed, no `@e` selectors without `--allow-at-e` (matches the reward-policy thinking in `internal/rewardpolicy`) |

**Honesty note (AGENTS.md #7 analog):** a clean QL lint is weaker proof than the FTB pair's
lint+`verify`. Questlog has no HTTP surface — the live check is `/questlog reload` +
`Loaded N quests and M chapters from config.` in the server log, a manual step outside the
tool's offline boundary. The plan accepts this and says so in `lint --target questlog`
output's footer. What the offline gates *can* guarantee: valid JSON, resolvable references,
acyclic progression, registry conformance.

## 6. Milestones

| | milestone | acceptance |
|---|---|---|
| Q1 | Reference + pin: `skill/references/questlog-format.md` from the 3.6.0 docs/examples; pinned copy in `testdata/references/`; a `reference_test` parses it against the new registry | test fails on registry drift, in either direction (same pattern as the FTB reference test) |
| Q2 | Per-target schema: `Registry(target)`, Questlog objective+reward registry, spec `target` marker, decode/validate dispatch; FTB path byte-identical | existing suite untouched-green; new spec fixtures (valid + unknown-key + wrong-target). Landed: `internal/schema/target.go` (`Target`, `Registry(target, kind)`, `LookupFor`) dispatches to Q1's registry while `Lookup`/`Tasks`/`Rewards`/`PassThrough` stay byte-for-byte; `spec.Decode` reads the optional `target` marker (`ftb` default, unknown values rejected) and `spec.DecodeAs` backs `spec check --target` (explicit markers must agree, omitted ones take the flag); Questlog specs decode through their own raw shapes in `decode_questlog.go`, so FTB layout fields (`shape`/`size`/`tables`/`module`/`locale`) on a Questlog spec and Questlog-only fields on an FTB spec are unknown-key errors naming the key, with Questlog decode errors prefixed `target: questlog`; `Validate` dispatches to `validateQuestlog` (spec-local id graph only — QL1/QL3–QL8 stay their own milestones) and `Warnings` surfaces the deprecated `order` alias without failing; `Encode` round-trips the Questlog vocabulary. FTB decode/encode/validate are the original functions renamed behind the dispatch and the pre-existing suite is untouched-green. Fixtures: `testdata/specs/questlog/{valid,unknown_key,wrong_target_ftb_field,wrong_target_questlog_field,nested}.json`. Decisions: the spec-side chapter `number` maps to the Questlog chapter `order` (one model, as `number` already means chapter order for FTB); an objective type without a namespace is accepted and normalized to `questlog:<name>`, matching the mod's `QuestObjectiveRegistry.create`; `quest_complete.quest` stays a full resource location (`questlog:<chapter>/<id>`) while spec-level `dependencies` remain spec-local ids for QL4 to lower. |
| Q3 | Emitter: canonical JSON writer (fixed key order matching the reference doc order, 2-space, `\n`, atomic temp+rename, no symlinks) + `internal/emit/questlog.go` writing quests/ + chapters/ | golden byte-identical re-emit from a parsed-back read (the rule-5 analog: emit → parse → emit = same bytes); doc-order determinism test. Landed: `internal/emit/jsonw.go` is an order-preserving ordered-JSON writer (2-space, LF, `SetEscapeHTML(false)`, trailing LF; the parser keeps authored key order so the writer is a fixed point over its own output); `BuildQuestlog` renders the whole tree in memory, refuses a non-empty `--out`, checks the relative-path plan case-insensitively before writing, and writes `chapters/<stem>.json` + `quests/<stem>/<spec-id>.json` via `fsutil.WriteFileAtomic`. Quest files are the id (`questlog:<stem>/<spec-id>`, no id field, no signed longs); `sort_order` is authored `sort_order`, then the deprecated `order` alias, then chapter `Number×1000` + 0-based document position; `icon` is `{item: "<id>"}`; title mirrors the FTB rule (authored, else the first item objective's item name, else the prettified spec id). Goldens: `testdata/questlog/{valid,nested}`; tests cover goldens, two-run determinism, emit→parse→emit, field order, title/sort_order rules, and the no-HTML-escaping rule. |
| Q4 | Dependency lowering: spec `dependencies` → `requirements`/`quest_complete`, id-path mapping (§3), cycle + reachability analysis feeding QL5/QL6 | fixtures incl. a cycle and a dangling ref. Landed: `internal/progression` lowers spec-local `dependencies` to successor-side `{"type": "questlog:quest_complete", "quest": "questlog:<stem>/<id>"}` requirements; `Analyze`/`FromSpec` compute roots, cycles (deterministic `a -> b -> a` rendering) and reachability from cycle-free roots for QL5/QL6 reuse, and name both quests on a dangling ref. Decision: cross-chapter dependencies are lowered with the target's own chapter stem rather than rejected — `quest_complete.quest` is a full resource location, matching QL2's graph rule; the emitter still hard-errors on cycles and dangling refs. Fixtures: `testdata/specs/questlog/{cycle,dangling}.json`; tests cover cross-chapter cycle detection, dangling attribution and the exact lowered requirement. |
| Q5 | QL gates + `lint --target questlog`, powered by the `schemas/questlog/` documents (validated: 18/18 upstream example quests, 2/2 chapters pass; all negative controls rejected) | broken-quest fixtures reproduce each QL finding; exit codes match the FTB contract; offline metaschema test (validator never touches the network). Landed: `internal/gates/questlog.go` (`LintQuestlogDir`/`QuestlogOptions`, QL1–QL10; QL2 compiles the embedded `schemas/questlog/` documents with `jsonschema/v6` through a loader that refuses every URL outside the embedded set, flattens the `ValidationError` tree to pointer-bearing findings; QL5/QL6 reuse `internal/progression`; QL4 reuses `pack.KnownItemIDs`); `lint --target ftb|questlog` with `--items`/`--questlog-loose`/`--allow-at-e`, exit 3 for a QL5 cycle, shared `--json` array, honesty-note footer. Fixtures: `testdata/questlog-lint/{ql1-path,ql2-unknown-field,ql3-dangling,ql4-item,ql5-cycle,ql6-unreachable,ql7-required-amount,ql8-duplicates,ql9-todo,ql10-at-e}` plus a shared `items.json`; `testdata/questlog/{valid,nested}` stay clean (only the QL4-skip WARN). `TestQuestlogSchemaCompileIsOffline` runs compile+validate with a failing `http.RoundTripper`. |
| Q6 | `build --target questlog` end-to-end + README/PLAN/QUESTLINE-PLAN table updates | `tools/dev.sh` green including the new cross-compile rows; a full example spec → staging dir golden. Landed: `build --target ftb|questlog` (spec marker wins, `--target` guards; `--format`/`--module` refused on a questlog build — FTB concepts with no Questlog meaning, QUESTLOG-PLAN §4) writing `internal/emit.BuildQuestlog`'s staging tree; `merge`/`layout`/`balance`/`verify` refuse a staging tree with a pointer at `lint --target questlog` (`cmd/ftb-questgen/ftbonly.go`, structural detection: a `quests/` directory, or `chapters/` holding `.json` and no `.snbt` — the same look-at-the-files rule as §1.1); `cmd/ftb-questgen/questlog_build_cli_test.go` pins the §10 end-to-end (`testdata/specs/questlog/valid.json` → build → byte-identical to the `testdata/questlog/valid` golden → lints clean) plus the flag refusals and the four guards; usage text updated. QL8 also gained the `order`-alias WARN the schema `$comment` documents (fixture `ql8-order`). Docs: PLAN.md §7's QL row, README.md's Questlog section, this header. dev.sh needed no new rows (it runs the shared gates). |
| Q7 | (deferred) `generate` emits Questlog-target specs from the graph; Questlog-only objective vocabulary for gen; optional `convert` (read an existing FTB book, emit a Questlog translation, lossy-report attached) | separate mini-plan when Q6 ships |

## 7. Testing strategy

- **Golden fixtures** under `testdata/questlog/`: an example spec mirroring Questlog's own
  `examples/questlog/` (linear chain, OR-objective, choice reward, hidden quest) emitted
  byte-stable.
- **Round-trip**: emit → parse with stdlib → emit again ⇒ byte-identical (rule 5 analog).
- **Broken fixtures**: one per QL gate, asserting the exact finding text.
- **Registry/reference drift test** per Q1.
- **FTB non-regression**: the whole existing suite must stay green untouched — Q2's dispatch
  is the riskiest change and its acceptance is "nothing moved".
- No network, no game, no `os/exec`; `--items` manifests come from `pack manifest build` as today.

## 8. Risks

| risk | mitigation |
|---|---|
| Questlog moves fast (3.6.0; in-game editor writes these files) and its docs may lag its code | pin to the source zip's commit; the registry is generated *from* the pinned `QuestObjectiveRegistry`/`QuestRewardRegistry` class lists, checked into the reference doc with class names quoted |
| objective semantics differ subtly from FTB's inventory checks (e.g. `item_obtain` counts acquisitions, not held inventory) | the mapping table documents semantics per row; spec authoring guide says which FTB habits don't transfer |
| `sort_order` collisions with hand-added quests | QL8 warns; docs recommend spacing of 1000 |
| two targets in one spec | decode rejects: one target per spec; cross-target questlines go through separate specs |
| `components` matching in Questlog item predicates | Q2 models `components` as a free-form string→string map (the docs' examples are strings); refine when a real fixture with components arrives — same no-fixture-no-trust rule as the JSON5 line |

## 9. Deliberately out

- Touching live instances (`~/.local/share/PrismLauncher/...`) — staging only, copy is manual.
- A Questlog *reader* as the input of `merge`-style operations — Questlog has no book to merge into.
- Runtime verification bridge (the FTB `verify` analog) — no HTTP surface exists; revisit only
  if upstream adds one.
- The in-game Quest Editor as a review UI — our review artifact is the spec, unchanged.
- Questlog's UI/palette/sound options beyond pass-through of the spec-authored ones.

## 10. Definition of done (this plan)

1. `python3 skill/scripts/selftest.py` green; `go build ./... && go vet ./... && go test ./...` green; `tools/dev.sh` green. **Met** (run at the QL6 cutover commit).
2. `build --target questlog` emits a spec's chapters and quests as byte-stable JSON, and
   `lint --target questlog` on that output exits 0. **Met** — `TestQuestlogBuildCLIEndToEnd`
   pins the full chain (spec fixture → build → byte-identical golden → clean lint).
3. Every QL gate has a reproducing broken fixture. **Met** — `testdata/questlog-lint/` holds
   one tree per gate (ql1-path … ql10-at-e, plus ql8-order for the `order` alias), each pinned
   to its exact finding in `internal/gates/questlog_test.go`.
4. This file, README.md and PLAN.md §7's milestone table reflect the shipped state. **Met.**

Remaining follow-ups are Q7 (deferred by design) and the two small items the milestones left
open, filed in bd under the parent issue: richer QL3 rich-text link coverage (`image:` links)
and a live `/questlog reload` spot check on a real instance (out of the tool's offline
boundary; a human step, not a milestone).
