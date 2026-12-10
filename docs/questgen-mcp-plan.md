# QuestGen-MCP — auto-generated, visually verified quest books

Plan for a tool that generates FTB Quests quest books for a modpack **and verifies them in a running
client**, by combining:

| Component | Role | Source |
| --- | --- | --- |
| **AutoQuestGen** | Generation core: pack scanning (items/recipes/progression), campaign + scenario layout, artwork, shop, SNBT export. MIT. | [Antidqrk/AutoQuestGen](https://github.com/Antidqrk/AutoQuestGen) |
| **ftbquests-visual-mcp** | Verification + read-back channel: MCP tools that screenshot the real FTB Quests GUI from a running NeoForge 1.21.1 client, plus quest-map/chapter/quest data reads and (with `readOnly:false`) live edits. MIT. | [RedyRT/ftbquests-visual-mcp](https://github.com/RedyRT/ftbquests-visual-mcp) |

The core idea: **AutoQuestGen produces, the visual MCP closes the loop.** Generation is fast and
offline but blind; screenshots of the real in-game questbook catch layout overlap, clipped text,
broken icons and dependency spaghetti that a file linter cannot see, and the same MCP can apply
small live fixes without a full regen.

## 0. Decisions (closed questions)

| Question | Decision |
| --- | --- |
| Target version/loader | **1.21.1 NeoForge only** — full generation + visual-verification loop |
| How to drive AutoQuestGen | **Vendor as library** — import modules from a pinned clone, no GUI, no exe |
| Verification instance | **Fresh minimal instance** — new 1.21.1 NeoForge profile with FTB Quests + deps only, for clean screenshots |
| Bridge mutations | **`readOnly: false`** — `ftbq_edit_object` live fixes allowed during the loop; bridge credential files stay gitignored |
| M1 mode | **Headless library** on Linux, Python 3.13 venv, `run_tests.py --no-gui` |
| First demo book style | **Epic · ATM-inspired** (45+ chapters, campaign goal, artwork, optional shop) |
| Milestone tracking | **Plan doc only** — no beads issues for this work |
| Fidelity bar before sharing | **Generation-safe** — loads, lints clean, screenshots look sane, short playtest doesn't break the book |

---

## 1. Architecture

```
                    ┌────────────────────────────┐
                    │  questgen CLI / agent skill │
                    └─────┬───────────────┬──────┘
             generate     │               │  verify / fix
                          ▼               ▼
   ┌────────────────────────────┐   ┌──────────────────────────────┐
   │ AutoQuestGen core (Python) │   │ ftbquests-visual-mcp bridge   │
   │  quest_packdata / scenario │   │  NeoForge 1.21.1 client + JAR │
   │  campaign / layout / shop  │   │  ftbq_get_quest_map           │
   │  → SNBT out                │   │  ftbq_render_chapter/quest    │
   └──────────┬─────────────────┘   │  ftbq_edit_object (readOnly=N)│
              ▼                     └──────────────┬───────────────┘
   <instance>/config/ftbquests/quests/*.snbt        │ screenshots
              │                                     ▼
              └── /ftbquests reload ──►  agent reviews PNGs → patch loop
```

### 1.1 Generation layer (headless AutoQuestGen)

AutoQuestGen ships its logic as importable modules (`quest_packdata.py`, `mod_progression.py`,
`quest_scenarios.py`, `quest_campaign.py`, `quest_layout.py`, `quest_shop.py`) and its own test
runner has a `--no-gui` mode, so the Tk desktop app is *not* required for generation. We drive the
library directly instead of scraping the GUI:

1. **Pack scan** — point `quest_packdata` at a Prism Launcher instance
   (`~/.local/share/PrismLauncher/instances/<name>/`) to read installed JARs, items and recipes.
2. **Book spec** — our own config layer (JSON/YAML) that maps human intent onto AutoQuestGen
   options: book scope (`epic/balanced`), campaign goal ("defeat the Gaia Guardian"), selected
   mods, node sizes, artwork set, optional emerald shop.
3. **Generate** — call the scenario/campaign/layout modules to produce chapters + quests.
4. **Write + validate** — emit into `config/ftbquests/quests/` and lint the result against the
   ftb-quests skill rules before anything touches a live client:
   - 16-char uppercase-hex IDs (`0-9A-F` only) for every object
   - SNBT syntax: no commas between fields, inline `{ }` with commas, typed numbers (`d`/`L`/`f`)
   - every `chapter.<id>.title` / `quest.<id>.title` etc. has a matching `lang/en_us.snbt` key
   - `filename` field equals the chapter file name; reward `type` values unprefixed (`"item"`)
   - dependency graph is acyclic and all targets exist

### 1.2 Verification layer (visual MCP)

Requirements from that repo, exactly:

- Minecraft **1.21.1 NeoForge** client (e.g. a Prism instance with NeoForge 21.1.x), with
  FTB Quests **2101.1.38** / FTB Library / FTB Teams / Architectury and the bridge JAR
  (`ftbquests-bridge-neoforge-1.21.1-1.2.1-visual.1.jar`) in `mods/`.
- TypeScript MCP companion built from `ftbquests-plugin/mcp-server` (`npm ci && npm run build`),
  registered as a stdio server with `FTBQUESTS_SERVER_DIR` set to the **instance directory**.
- A **loaded world** (single-player is fine); captures fail with `no_world` /
  `quests_not_synchronized` otherwise.

Verification loop per chapter:

1. `ftbq_client_state` — confirm world loaded, quests synced.
2. `ftbq_get_quest_map` (server backend) — list chapter/quest IDs to enumerate what to render.
3. `ftbq_render_chapter { id, fit: true }` — one capture per chapter; note `clipped: true` in
   metadata (chapter larger than min zoom ⇒ capture the center region plus extra framed shots).
4. `ftbq_render_quest { id }` — spot-check detail pages for high-value quests (milestones, boss
   quests, shop quests) and any quest the layout flagged.
5. Agent reviews each PNG for: overlapping nodes, dependency lines crossing through icons,
   truncated titles/subtitles, wrong/missing icons, `hide_until_deps_visible` dead space,
   artwork covering quest text.
6. **Fix** — two tiers:
   - *Small fixes* (title wording, icon swap, node size, `x/y` nudge, group move): write SNBT and
     `/ftbquests reload`, or use `ftbq_edit_object` with `readOnly:false` for live group moves.
   - *Structural fixes* (dependency order, quest merges, whole-chapter layout): re-run generation
     with an adjusted book spec, then re-verify only affected chapters.

Captures are one-at-a-time (`capture_busy`) and the model must wait for each render — the loop is
sequential per chapter, fine at 45-chapter scale because it runs unattended.

### 1.3 Version scope

Decisions above narrow this project to **1.21.1 NeoForge**, which removes the compat matrix as a
risk: generation and visual verification always target the same version. Packs on other
loaders/versions are out of scope until the visual tooling or AutoQuestGen grows support for
them; the CLI should still refuse cleanly (and say so) rather than half-run.

---

## 2. Deliverables

```
scripts/questgen/
├── cli.py               # questgen scan|spec|generate|lint|install|verify|fix
├── book_spec.schema.json
├── aqg_bridge.py        # headless AutoQuestGen driver (imports its modules)
├── snbt_lint.py         # ftb-quests skill rules as executable checks
├── verify_loop.py       # visual-MCP client: state → map → renders → findings report
├── fixer.py             # SNBT patcher + regen-with-adjusted-spec
└── README.md
.opencode/skills/questgen/SKILL.md   # so agents can run the whole loop
```

- **CLI** is the canonical entry point; the **skill** wraps it so any agent session can run
  `questgen generate --spec book.json && questgen verify --instance <name>`.
- Findings are written to `logs/questgen/<timestamp>/report.md` with per-chapter screenshots
  attached, so a human can review what the agent verified.

## 3. Milestones

| # | Milestone | Done when |
| --- | --- | --- |
| M1 | Vendor/clone AutoQuestGen, prove headless generation on this Linux box (Python 3.13 venv, `run_tests.py --no-gui` green) against one Prism instance | ✅ **DONE** — see "M1 results" below |
| M2 | `snbt_lint.py` implements the skill's rules; lint passes on AutoQuestGen's own output for a real pack | ✅ **DONE** — R1–R7 validated against the real aero smp book (0 hard) and the generated book (0 hard, 0 warn) |
| M3 | Visual MCP stood up: bridge JAR in a 1.21.1 NeoForge test instance, companion built, `ftbq_client_state` green in a loaded world | ✅ **DONE** — see "M3 results" |
| M4 | `verify_loop.py` renders every chapter + sampled quests and emits a findings report | ✅ **DONE** — 41/41 renders + findings report (`build/questgen-m3/report.md`); key finding F1 (1877 missing-item placeholders) found and fixed by the resolver |
| M5 | Fix loop: small-fix patcher with reload + re-render; regen path for structural issues | ✅ **core proven** — `missing_item_resolver.py` fixed 1869/1877 placeholders in place, verified by re-render in the full-pack clone |
| M6 | Skill + docs; end-to-end demo on a real modpack (e.g. ATM-style 1.21.1 pack), playtest pass | ✅ skill packaged standalone in `.agnostic-ai/skills/questgen/` (synced to 4 agent targets); **launcher-neutral verified on Prism AND Trident**; formal playtest pass still open |

### M1 results (Dec 2026)

- AutoQuestGen vendored at commit `e03fc55639ab8bdeaf7ba9ec936fd2b5a5f8bce6`; Python 3.13.13
  venv via `uv`; `run_tests.py --no-gui` ran headless on Linux.
- **AutoQuestGen has a real CLI**: `autoquestgen.py --build MODS_DIR OUT_DIR [--preset epic]
  [--goal TEXT] [--shop] ...` — headless generation needs no GUI wrapping at all.
- Full Epic book generated from aero smp (1.21.1 NeoForge, 305 mods, FTB Quests 2101.1.40):
  **41 chapters, 9 groups, shop chapter, 4 reward tables, AutoQuestGen-Art.zip** in
  `build/questgen-m1/aero-smp-out`. The instance's `mods/` folder is only read, never written.
- Goal matching requires an index-known goal (advancement/item/entity/structure/curated
  `milestone`); free-text goals are rejected. `list_goals.py` lists what resolves.
- **Format gap found and closed**: AutoQuestGen targets the 1.20.1 FTB Quests format, but the
  1.21.1 books use object-form items/icons and lang-localized text. `snbt_upconvert.py`
  converts the generated book in place: 1362 `item:`/`icon:` string→object fixes, 1898 lang
  keys (808 quest titles, 600 quest descriptions, 41 chapter titles, 9 group titles,
  4 task titles, subtitles), data.snbt icon/title/fallback_locale fixes — validated field-by-field
  against the real working 1.21.1 book. The upconverted book lints 0 hard / 0 warnings.

### M3 results (Dec 2026)

- Fresh Prism instance **questgen-verify**: NeoForge 21.1.265 (the visual stack's tested version)
  + FTB Quests 2101.1.40 / Library 2101.1.41 / Teams 2101.1.12 / Architectury 13.0.11 copied
  from aero smp (no CurseForge key needed).
- Bridge mod built from source via `vendor/ftbquests-visual-mcp/build-prism.py` (Prism-adapted
  variant of `build-local.py`; resolves classpath from the NeoForge installer manifest + Prism's
  meta caches, compiles with Prism's bundled JDK 21).
- MCP companion registered in T3 as `ftbquests` (note: `FTBQUESTS_SERVER_DIR` must point at the
  instance's `minecraft/` subdir on Prism, not the instance root).
- The **mcpfabric** mod (Modrinth, NeoForge 1.21.1) is co-installed on port 25699 to drive the
  client (world creation through `enableMenuUiControl`, join via `join_world`) since the visual
  bridge is capture-only. Its config is pre-seeded; `pauseOnLostFocus` pauses when the window
  loses focus, so re-focus (xdotool) before captures.
- `npm run smoke` passed live: chapter + quest PNG captures from the running client.
- The upconverted generated book **loaded in-game** (`questsLoaded: true`) — final confirmation
  the 1.20.1→1.21.1 conversion works.
- Gotcha: the game silently strips the AutoQuestGen-Art resource pack from options if the zip
  is missing at boot ("doesn't seem to exist anymore"). The zip must be in `resourcepacks/`
  *before* the client starts; enable via `options.txt` `resourcePacks` entry.
- `render_chapters.mjs` rendered **41/41 chapters** from the live client into
  `build/questgen-m3/renders/` (report.json per chapter; artwork verified visually after
  enabling the art pack).
- **M4/M5 update:** verification moved to `questgen-pack`, a clone of aero smp with the bridge +
  mcpfabric jars added — the minimal instance cannot render modded item icons (findings report:
  `build/questgen-m3/report.md`). `missing_item_resolver.py` repaired 1869 of 1877
  `ftbquests:missing_item` placeholders by validating each target id against the pack's real
  jars; re-render confirms modded icons now display on every node.
- **M6 update (skill packaging):** the skill now lives self-contained at
  `.agnostic-ai/skills/questgen/` (source of truth; `agnostic-ai sync` transpiles it to
  `.opencode`, `.claude`, `.agents`, `.pi`). Pinned-commit `bootstrap.sh` clones AutoQuestGen
  `e03fc55` and ftbquests-visual-mcp `0e1308e` into `work/`, builds the venv, compiles the
  bridge, builds the MCP companion, downloads mcpfabric from Modrinth. Standalone verified:
  fresh `bootstrap.sh` in a scratch work dir + `generate_book.sh` produced a lint-clean book
  with no project-local state.
- **Launcher-neutral verification proven on Trident/Polymerium:** instance created via the
  `trident` MCP (packages from its **authorized CurseForge repo** — no API key needed),
  installed through the **`persist/` layer** (`persist/mods`, `persist/config/ftbquests/quests`,
  `persist/resourcepacks`, properties-format `persist/options.txt`), launched via the trident
  **CLI** (`trident run -I <key> -u <name> --mode FireAndForget`; the MCP does not expose run),
  book loaded (`questsLoaded: true`), chapter renders captured
  (`build/questgen-m3/renders-trident/`). `build-bridge.py` replaces build-prism.py:
  launcher-neutral, searches library caches in a chain (trident → Prism); the built jar is
  portable across launchers. Trident gotchas learned: `build/` is disposable (use `persist/`),
  saves live in `build/saves` until moved to `persist/`, `options.txt` is flat properties
  (braces/trailing commas corrupt the resource-pack list silently), and the bridge jar only
  needs compiling once on any launcher whose cache holds the SRG-remapped client.
- **M6 slim pass (planned):** the visual rig becomes optional; geometry is checked
  offline (`layout_check.py`) and the core skill drops to four commands and one
  runtime. Plan: `docs/plans/questgen-slim-plan.md`.
- **M6 follow-up (2026-12-10, pack-b three-questline run):** merging generated chapters into a
  live book exposed a missing pipeline stage (donor prep) and five silent-corruption bugs. The
  headline: FTB Quests ids are signed 64-bit longs, so a 16-hex id starting with 8–F is
  regenerated on load (orphaning lang keys and dropping the chapter's group). AutoQuestGen
  already masks the sign bit (`ftb_id`, `autoquestgen.py:361`); the run's ad-hoc prep script did
  not, and ~50% of its ids were rejected. Fix plan: `docs/plans/questgen-skill-fixes.md`.

## 4. Risks / open questions

1. **AutoQuestGen internal API is undocumented** — it's a 9-commit beta whose public surface is the
   GUI. M1 must treat module signatures as the contract and pin the commit we vendor.
2. **Windows-verified only** — source is meant to run offline and cross-platform, but packaging
   (`build_release.py`, Tk) was verified on Windows; Linux headless is the part we prove in M1.
3. **`ftbq_get_quest_map` needs a server backend** — in a single-player integrated server that's
   fine; for dedicated-server-only setups, IDs can fall back to parsing our own generated SNBT
   (we wrote the IDs, we know them).
4. **Screenshot review is the agent's judgment call** — findings are advisory; the report keeps a
   human in the loop before installing to any pack the player cares about.
5. **Mutations are enabled by decision** — with `readOnly: false`, bridge operations can change or
   delete quest content and command rewards can execute server commands when claimed. The fresh
   minimal instance exists partly to absorb that risk; never point a mutable bridge at a
   real pack, and keep both generated credential files out of version control.
6. **Artwork distribution** — AutoQuestGen books using custom art need its companion
   `AutoQuestGen-Art.zip` resource pack enabled by players; the tool should detect art usage and
   copy/export the pack with the book.
7. **RESOLVED (was: format drift)** — AutoQuestGen targets the 1.20.1 SNBT format while the
   visual loop needs 1.21.1; closed by `snbt_upconvert.py` (see M1 results). The upconverted
   book still needs the M3 in-game load check as final confirmation.

## 5. First concrete step

M1: clone AutoQuestGen into `~/.t3/projects/minecraft/vendor/` (or a sibling), set up the 3.13
venv, run `run_tests.py --no-gui`, then attempt one headless scan+generate against an existing
1.21.1 Prism instance and inspect the emitted SNBT with `snbt_lint`'s first rules. Tracking stays
in this document (decision above), not beads.
