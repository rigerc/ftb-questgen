# ftb-questgen — questline agent plan (Go)

Status: **draft** · extends [PLAN.md](PLAN.md) (M0–M9 foundation, unchanged) · hosts: **Linux**
first, portable by the §4 contract · reasoning: **host agent only** (Claude Code / Codex CLI)

This plan turns ftb-questgen from "one mod's questline tool" into the **Minecraft Questline
Agent**: a local toolkit that scans a whole NeoForge modpack, builds a knowledge base and a
progression graph, and — driven by the host agent — generates, validates, exports and
deploys complete FTB Quests books. The Python design it replaces is the same product; the
language, the safety boundaries and the version pins are ours.

## 0. Relationship to PLAN.md

[PLAN.md](PLAN.md) remains the foundation plan and is not superseded: the SNBT parser, the
id rules (§1), the style adapters, the gates R1–R19, the pack scan and the spec-first
generation pipeline are all prerequisites for this plan. What changes:

| concern | PLAN.md (M0–M9) | this plan adds |
|---|---|---|
| scope | one mod's donor questline → merge | whole-modpack knowledge → full book → deploy |
| reasoning | templated specs, human prose | host agent authors prose, research, progression decisions |
| knowledge | pack scan in memory, per run | persistent global + project JSON knowledge stores |
| output | merged chapter in a live book | portable workspace export + approved deployment |
| surface | ~10 subcommands | full agent-facing surface (§6), uniform JSON envelope |

The division of labor is the same principle the Python plan stated, restated in Go terms:

> **The binary owns every deterministic operation and every file write. The host agent owns
> reasoning.** The agent never writes quest files, never invents registry ids, and never
> bypasses an approval gate — the CLI is the only path to disk.

## 1. Decisions (interview results — binding)

| Area | Decision |
|---|---|
| Home | one module, `go/ftb-questgen`; agent milestones extend M0–M9 |
| AI architecture | host-agent reasoning only; the binary makes no LLM/API calls, ever |
| Network | fully offline. Only `verify` may open a socket, only `127.0.0.1`. Research is done by the agent and handed in as files (§5.4) |
| Runtime inspection helper | deferred to the last milestone, as a separate component with a scoped `os/exec` exception (§5.8) |
| Version targets | pinned pair: 1.20.1 Forge `v2001.4.22`, 1.21.1 NeoForge `v2101.1.40`; **plus a JSON5 storage line** for newer FTB Quests, detection-first and experimental until a real fixture exists (§5.6) |
| Dependencies | small vetted deps allowed: `gopkg.in/yaml.v3` (already M8), one JSON5 reader if a good one vets out, otherwise hand-rolled, and **`github.com/santhosh-tekuri/jsonschema/v6` for the Questlog target's QL2 gate** (QUESTLOG-PLAN.md §1, `schemas/questlog/README.md`). No CLI framework, no logging framework, no graph library — the DAG code is ours |
| Deployment | transactional deploy + backup + rollback, gated by an approval artifact the engine checks (§5.7) |
| CLI surface | full 15-command agent surface (§6), absorbing the existing verbs |
| Pipeline machinery | none. Single-pass, idempotent, cheap commands; run records for status, no state machine, no worker pools |
| Knowledge storage | global library + per-project store, JSON files with provenance and confidence (§5.2) |

## 2. Architecture

```
Host agent (Claude Code / Codex)
  reasoning, research (own browsing), prose authoring, orchestration
        │  CLI + JSON envelopes only
        ▼
ftb-questgen (one static Go binary)
  ├── project/        project model, init, config, status, run records
  ├── knowledge/      global + project stores, provenance, snapshots
  ├── pack/           jar/datapack/config scanning  (exists: M7)
  ├── graph/          progression DAG: nodes, typed edges, cycles, bottlenecks
  ├── gen/            knowledge + graph → draft specs   (extends M7 gen)
  ├── snbt/ book/     SNBT parse/emit, book model      (M1, M4)
  ├── json5/          JSON5 reader/writer for the newer FTB storage line
  ├── gates/          deterministic validation         (M2, M3, M6 + new checks)
  ├── export/         workspace export + manifest
  ├── deploy/         transactional install, backup, rollback, approval gate
  ├── runtime/        inspection helper manager        (last milestone, scoped os/exec)
  └── fsutil/         atomic writes, newlines, case-collision (exists)
```

Every arrow from agent to disk goes through a command that validates its inputs. The agent's
research findings enter as **files in a research inbox** with provenance; they are classified
and stored by the binary, and never silently override pack-scanned or runtime-verified facts.

## 3. Repository additions

```text
go/ftb-questgen/
├── cmd/ftb-questgen/        + init, detect, analyze, research, validate, review,
│                              status, export, deploy, rollback, compat, resume
├── internal/
│   ├── project/             project dir model, config decode, run records
│   ├── knowledge/           stores, record model, provenance/confidence, snapshots
│   ├── graph/               progression DAG (own package, no graph dep)
│   ├── research/            inbox contract, classification, conflict rules
│   ├── json5/               JSON5 reader/writer (or vetted dep behind this API)
│   ├── export/              workspace export, manifest, sha256
│   ├── deploy/              transaction staging, approval check, backup, rollback
│   └── runtime/             helper build/run manager (os/exec lives only here)
├── schemas/                 JSON Schemas of every file the agent may read or write
├── SKILL.md                 agent integration source (synced out; generated copies
│                            under .claude/.agents are not edited here)
└── testdata/
    ├── knowledge/           store fixtures, provenance conflicts
    ├── progression/         graph fixtures incl. cycles, alt-methods, cross-mod
    ├── json5/               a real JSON5-format book, when obtainable
    └── exports/             golden export manifests
```

The project-facing layout of a *questline project* (created by `init`):

```text
<project>/
├── quest-agent.json          config: paths, profile, narrative, quality
├── knowledge/                manifest.json, mods.json, items.json, recipes.json,
│                             tags.json, relationships.json, research.json,
│                             provenance.json
├── progression/              graph.json, chapters-plan.json
├── specs/                    per-mod draft specs (reviewable artifact, PLAN §6.12)
├── runs/                     one run record per command invocation (status/review)
├── output/                   exports + approval artifacts
└── inbox/research/           agent-dropped findings, pre-classification
```

## 4. Data model (sketch)

```go
// knowledge/record.go — every reusable record
type Record struct {
    ID        string   // stable, e.g. "mod:create", "item:create:cogwheel"
    Kind      Kind     // mod | item | recipe | tag | machine | relationship | research
    Source    string   // mod id + version it came from
    Compat    string   // "1.21.1-neo" style compatibility tag
    Method    string   // runtime-verified | pack-scan | docs | agent-inferred
    Confidence string  // verified | high | medium | low
    Provenance string  // where it came from: jar path, inbox file, ...
    Content   any      // kind-specific payload
    SHA       string   // sha256 of Content, for snapshot diffs
}

// graph/node.go
type Node struct {
    ID       string       // item, machine, or abstract step
    Kind     NodeKind
    Unlock   []string     // what gates it (advancement, machine, ...)
    Alt      [][]Edge     // alternative production methods, each independently sufficient
}
type Edge struct {
    To   string
    Kind EdgeKind    // crafts-into | requires | unlocks
    Via  string      // recipe/machine that provides the edge
}
```

Ids for *quest objects* remain `ids.ID` (uint64, `[2, 2^63)`, PLAN §6.5) — the knowledge
layer's string ids are a different namespace and never collide with them.

## 5. Subsystems

### 5.1 Project model

`init` creates the project layout, records the instance paths (`--instance` or auto-detected
sibling `mods/`, `config/`, `kubejs/`, existing `ftbquests/`), and writes `quest-agent.json`.
A project root may also be a **packwiz pack**: its TOML index (`pack.toml` + `mods/*.toml`)
names every mod with exact version and file hash ([packwiz](https://github.com/packwiz/packwiz),
MIT, Go) — a cleaner manifest than guessing from `mods/` filenames, and its git-committed
packs are stable real-world fixtures. Read-only: the binary parses the index and never
executes or downloads.

**Reference: GoMCTools pack loader** ([`internal/modpack/pack.go`](https://github.com/ItzDabbzz/GoMCTools/blob/main/internal/modpack/pack.go),
reviewed 2026-12). Prism's `.index` metadata *is* packwiz-format TOML, so a packwiz reader
covers Prism instances too. Patterns adopted as requirements: **peek-before-claim** detection
(probe a candidate manifest for its `manifestType` before the format claims it) and an
explicit **source-priority rule** (Prism over CurseForge when both are visible), both
documented in `detect`. Patterns rejected: aborting a whole scan on one unparseable
metadata file, hard-failing when optional metadata (`.index`) is absent, and a missing
manifest silently yielding an empty result — our `scan` degrades per file and per source
(`scan` acceptance, M12), and a detected-but-unreadable manifest is an error. The
`x-prismlauncher-loaders/-mc-versions/-release-type` fields are the checklist for what the
packwiz reader carries into knowledge.
Every command takes `--project`. Config is JSON; unknown keys are errors (PLAN §6.7).
`detect` is the project-scoped environment probe: loader and MC version from the pack, FTB
Quests version from the jar manifest, storage style (SNBT/JSON5, lang/inline), bridge port
state, writability. It exits **4** when the pack is outside the pinned pair and no JSON5
adapter claims it. The binary-level `doctor` (PLAN §4) stays.

### 5.2 Knowledge engine

Two stores, one record model:

- **Global library** — reusable per-mod facts keyed by `mod@version` + compat tag. Default
  location is `os.UserConfigDir()/quest-agent/knowledge` (XDG-respecting; the Python plan's
  hard-coded `~/.local/share` is dropped per the portability contract — `--global-dir`
  overrides). Writes are atomic, append-only-ish per snapshot: `snapshots/<utc-ts>/`.
- **Project store** — the project's `knowledge/`, derived from the global library + this
  pack's scan + this project's research. `manifest.json` pins which global snapshots were
  merged, so a project is reproducible from its manifest alone.

Rules carried over from the Python design, kept: every record carries method +
confidence + provenance + sha256; big datasets split per kind, never one giant file;
`agent-inferred` records may never be promoted to `verified` by anything except a pack scan
or runtime extraction that confirms them.

### 5.3 Scanner and analyze

`scan --profile quick|deep` runs `internal/pack` over the whole pack (jars, nested jars,
datapack recipes, tags, KubeJS scripts) and writes the project knowledge files. `analyze`
builds on it: dedupes items, resolves which recipes are actually obtainable, and writes
`relationships.json` (cross-mod usage: item X from mod A is an ingredient in mod B's recipe).
Scan is read-only and byte-deterministic in output ordering (registry-name byte order).

### 5.4 Research (offline inbox)

The binary does not browse. The contract:

1. The agent researches with its own tools and drops JSON files into `inbox/research/`,
   each against `schemas/research.schema.json`: claims, source URLs, retrieval date,
   target mod/items, proposed relationships.
2. `research ingest` validates, classifies every claim as `agent-inferred`/`docs`, detects
   conflicts with pack-scanned facts, and appends to `knowledge/research.json` with
   provenance. Conflicts are recorded, not resolved silently — the pack scan wins.
3. `research list --kind unconfirmed` is the agent's work queue: what still lacks evidence.

Downloads and their sha256/integrity metadata, when the agent fetches anything, live in the
agent's own space; only normalized findings cross the boundary, and they arrive as data.

### 5.5 Progression graph

`internal/graph` builds the DAG the Python plan describes, deterministically:

- nodes from knowledge: craftable items, uncraftable prerequisites, machines, abstract steps;
- edges from recipes (PLAN §8 rules 1–5 apply unchanged: chains from the graph, ubiquitous
  intermediates deduped to chapter-level prerequisites, cross-mod links first-class);
- **alternative production methods** are `Alt` groups — a node is unlocked when any one
  alternative is satisfied; quests may reference one alternative each;
- cycle detection is a hard generation error naming the cycle (already PLAN §8);
- deterministic scoring for chapter organization: topological depth (progression stage),
  fan-out (bottlenecks worth a dedicated quest), mod attribution (adaptive organization's
  primary axis), unlock gates (branch points → optional questlines).

Output is `progression/graph.json` + `chapters-plan.json`. The plan — chapter axes, stage
bands, optional branches — is data the agent can review and edit before any quest is
written, mirroring the spec-review principle at a higher level.

### 5.6 FTB Quests adapter: SNBT pins + JSON5 line

- The two pinned tags remain authoritative for everything we generate by default; style
  detection (lang vs inline) is structural, as settled in PLAN §1.1.
- **JSON5 line**: newer FTB Quests releases moved quest/progress storage to JSON5. The plan
  adds `internal/json5` (a permissive reader in the `internal/snbt` spirit — preserve
  unknown fields, tolerate FTB's comment/quote idioms — or one vetted dependency behind the
  same API) plus a serializer. Rules:
  - `compat` detects the installed format first (file content, not version-number guess);
  - the JSON5 serializer is **experimental** and requires explicit `--format json5`; the
    default is always a pinned SNBT style;
  - until a real JSON5-format book fixture is committed under `testdata/json5/`, the
    serializer refuses to be the target of `deploy` and `validate` reports it as
    `passed_with_warnings` at best. No fixture, no trust — same philosophy as M1's
    byte-identical round-trip.
- Capability matrix (task/reward types, fields) is per-target data in `internal/schema`,
  extended from the 11/12-type reference, with a test asserting coverage per pin.

### 5.7 Generation, validation, review

`generate` consumes knowledge + progression plan + config (progression mode
`vanilla-gated|graph|hybrid`, organization `mod|stage|adaptive`, granularity, coverage,
narrative tone/style/intensity, quality) and emits **draft specs** — never books (PLAN
§6.12). Titles/subtitles templated from item names; description prose is `TODO:<key>`
placeholders the agent authors into the spec; the lint already flags any `TODO:` that
reaches a book (R20). Narrative config selects template sets and tone hints for the agent's
prose pass — it never makes the binary write prose.

**Behavioral reference (AutoQuestGen, under the PLAN §0 policy).** A trace of AutoQuestGen's
actual pipeline (AI chapter-planning path and `local_quest_doc()` offline path) confirms
patterns M14 replicates deliberately, as behavior only — its code is not ported, run or
depended on: per-chapter generation with per-chapter fallback (one failing chapter never
blocks the others); progression-ordered quests (ours: topological depth from the recipe
graph); sanitize-before-write (ours: the gates, which nothing bypasses); and the dual
AI/offline path (ours: deterministic structure + agent-authored prose with `TODO:` markers).
What it does *not* change: `missing_prereqs()`-style post-hoc repair is superseded by the
graph emitting prerequisites structurally, and `write_snbt()`/`build_chapters()` are
replaced by `internal/emit` — the trace's table maps to acceptance targets, not to
integration points.

`validate` = the full deterministic gate suite (gates R1–R19, layout geometry, spec check,
data.snbt schema, KubeJS cross-check) **plus the new whole-book checks**:

| check | what it proves |
|---|---|
| registry references | every item/fluid id in the book exists in the pack scan (the §1.7 barrier-block hole, closed offline) |
| reachability | no quest is unreachable from the chapter roots through dependencies |
| identifier uniqueness | quest/chapter/task/reward ids unique; knowledge-layer ids unique per kind |
| capability conformance | task/reward types exist in the detected target's schema |
| existing-content safety | a deploy/export touching an existing book reports exactly which files change |
| narrative integrity | no `TODO:` tokens, references resolve, required fields present |

Exit **3** on any hard finding. `review` produces the change report (what would be created,
modified or overwritten, per file, with ids) — the artifact the user reads before approving
a deploy.

### 5.8 Runtime inspection helper (last milestone)

The Java NeoForge mod that extracts runtime registries stays in the plan because static
scanning cannot enumerate registry contents reliably — but it is the **only** place the
no-`os/exec` rule bends:

- `internal/runtime` is a separate package and a separate subcommand (`inspect`); CI's
  `os/exec` grep excludes exactly that one file with a named comment, and nothing else may
  import it;
- the helper is compiled from a vendored source tree with the Gradle/Java toolchain
  detected from the target NeoForge version (never hard-coded — the Python plan's Java-25
  note is respected: detect, don't assume);
- it runs in a **temporary** instance assembled from the pack's mods, never the live one;
  writes JSON snapshots back; results enter knowledge as `runtime-verified`;
- snapshots are cached by (pack-hash, MC/loader/FTB version) so a re-run without changes
  rebuilds nothing;
- **the binary never executes AI-generated Java.** The helper's source is vendored,
  reviewed code, versioned like everything else.
- until this milestone ships, `analyze` marks every record it could not verify as
  `pack-scan`/`docs` and says so in `status`.

## 6. CLI surface

Subcommand dispatch stays stdlib-`flag`-per-subcommand. Existing verbs keep their flags and
gain `--json`/`--project` where applicable.

| command | responsibility | introduced |
|---|---|---|
| `init` | create questline project, record instance paths, write config | M10 |
| `detect` | project-scoped environment probe; exit 4 on unsupported | M10 |
| `scan` | modpack → knowledge (quick/deep profile) | M12 |
| `analyze` | knowledge → relationships, progression graph, chapters plan | M12 |
| `research` | `ingest` / `list` the offline research inbox | M13 |
| `generate` | knowledge + plan + config → draft specs | M14 |
| `build` | spec → book (existing, unchanged in spirit) | M4 |
| `validate` | deterministic gate suite + whole-book checks | M14 |
| `review` | change report for the current export/merge candidate | M14 |
| `status` | project + last-run records + suggested next action | M10 |
| `resume` | prints the last incomplete step's record and the command to re-run — commands are idempotent; there is no state machine to resume | M10 |
| `export` | portable workspace: book files, lang, manifest, validation report, compat info | M15 |
| `deploy` | transactional install into the instance, behind approval | M15 |
| `rollback` | restore the pre-deploy backup recorded in the deploy journal | M15 |
| `compat` | loader/MC/FTB version, storage style, capability matrix summary | M13 |
| `inspect` | runtime helper extraction (deferred milestone) | M16 |

`lint`, `layout`, `balance`, `verify`, `spec check`, `merge`, `doctor`, `version` remain as
built (PLAN §5). `merge` gains a `--project` mode that sources its book paths from the
project config.

**JSON envelope.** Every command, `--json`:

```json
{
  "schema_version": "1.0",
  "status": "success",
  "operation": "generate",
  "run_id": "2026-12-10T09-30-00Z-generate",
  "summary": { "chapters": 8, "quests": 175, "warnings": 2, "errors": 0 },
  "artifacts": ["specs/create.json"],
  "next_action": "validate"
}
```

`run_id` is UTC-timestamped (deterministic clock policy: run records may carry time, *book
content* may not — the PLAN §2 determinism rule is untouched). Machine output on stdout;
logs and diagnostics on stderr; `next_action` is the agent's steering hint.

**Exit codes:** `0` success · `1` operational failure · `2` invalid args/config · `3`
validation failure · `4` unsupported compatibility · `5` approval required (see deploy).

## 7. Existing questbooks

Two workflows, both already half-built by PLAN's merge/ids work:

- **New book** — generate → export; nothing touches an existing `ftbquests/` dir.
- **Extend existing** — `scan` imports the existing book into knowledge (via the M1
  parser: ids, deps, layout, lang preserved as read); `analyze` reports incomplete
  chapters, duplicate quests (same task item + overlapping deps → duplicate flag, semantic
  not byte comparison), and extension points; `generate` drafts specs only for the gaps;
  `build` + `merge` restamp into the existing book with all PLAN §6 id/backup/live-client
  rules. Existing ids are never regenerated unless restamp is explicitly asked.

The existing book on disk is input, never an implicit output target: `export` and `deploy`
are the only writers, both behind explicit commands.

## 8. Export and deployment

**Export (always).** `output/<export-id>/` containing the book files in the detected style,
lang files, `manifest.json` (file list + sha256 each + compat + validation report summary +
config snapshot), and `CHANGES.md` (the review report in prose). Portable: no absolute
paths inside; the manifest's hashes let `deploy` verify the artifact before touching
anything.

**Deploy (approval-gated).** Order of operations, all enforced in `internal/deploy`:

1. refuse while the bridge port answers or `runtime.json` is fresh (live-client rule, §4);
2. verify the export manifest hashes on disk;
3. diff against the destination; write `CHANGES` for this deploy; refuse on any case-only
   filename collision;
4. back up the destination files outside the book dir, UTC-timestamped, numeric suffixes;
5. stage to temp, re-validate staged output, then rename into place atomically;
6. record the deploy journal (`runs/`, backup path, manifest hash) — this is what
   `rollback` uses;
7. on any failure at any step: restore the backup, mark the run failed.

**The approval gate.** `deploy` exits **5** unless `<project>/output/<export-id>.approved`
exists and its contents equal the export's manifest sha256. The intended producer is the
user — the SKILL.md instructs the agent to present `review` + the diff and ask, and to
never create the approval file itself. The engine cannot verify intent, but it verifies the
artifact: approval is bound to this exact export, dies with the file, and is checked before
step 1. `rollback` needs no approval (it only restores).

## 9. Milestones

Phase 1 (M0–M9) is PLAN.md, unchanged; M1 is still the next step of that track. Phase 2
extends the same module; dependencies are noted so the tracks can interleave.

| # | scope | depends on | acceptance |
|---|---|---|---|
| **M10** | project model: `init`, `detect`, `status`, `resume`, config decode, run records, JSON envelope on all commands, exit-code matrix | M0 | `init` on a fixture instance dir produces the layout; every command emits the envelope; `detect` on the pinned-pair fixture reports loader/FTB/style and exits 4 on an unsupported fixture; `resume`/`status` read run records |
| **M11** | knowledge engine: record model, global + project stores, provenance/confidence, snapshots, manifest pinning, schemas | M10 | store fixtures round-trip; snapshot diffing works; a project reproducible from `manifest.json` alone; atomic-write + case-collision rules hold in the stores |
| **M12** | `scan` + `analyze`: whole-pack scan → knowledge; relationships; `internal/graph` progression DAG + chapters plan | M7, M11 | fixture pack (synthetic + ≥1 real pack) scans into knowledge; graph handles alt-methods, cross-mod edges, a cycle fixture fails naming the cycle; `chapters-plan.json` byte-identical across reruns |
| **M13** | `research` inbox + `compat` + capability matrix | M11 | inbox schema fixtures ingest with correct provenance classification; a conflicting claim is recorded not applied; `compat` prints the matrix for both pins |
| **M14** | `generate` (agent-driven) + `validate` whole-book checks + `review` | M4, M12 | synthetic pack: knowledge → chapters plan → specs → book with zero hard findings; registry-reference check catches a typo'd item the live-load check cannot (§1.7); reachability check catches an island; `review` names every file a merge/deploy would change |
| **M15** | `export` + `deploy` + `rollback` | M14 | golden export manifest; deploy refuses without the bound approval artifact (exit 5), refuses a live client, restores from backup on an injected mid-deploy failure; rollback restores byte-identical state |
| **M16** | runtime inspection helper: `internal/runtime`, vendored helper source, toolchain detection, temp-instance execution, snapshot cache, knowledge promotion | M12, M15 | helper builds against the detected toolchain of a fixture pack; temp instance never touches the live one; runtime snapshot cached by pack-hash; `pack-scan` records promoted to `runtime-verified` only where the snapshot confirms them; the CI `os/exec` allowlist covers exactly one file |

Each milestone leaves `go build/vet/test ./...` green on the CI matrix and ships its own
fixtures (§10).

## 10. Testing strategy

PLAN §10 carries over (round-trip oracle, goldens, negative fixtures, platform matrix,
property tests) and adds:

- **Knowledge fixtures** — store round-trips, provenance conflict cases, snapshot diffs,
  manifest reproducibility.
- **Graph fixtures** — diamond dependencies, alternative methods, cross-mod chains, a
  crafted cycle (hard error), bottleneck scoring golden.
- **Inbox fixtures** — valid/invalid research files, schema violations, conflict cases.
- **Whole-book negative fixtures** — typo'd item id, unreachable quest, duplicate task-item
  quest, `TODO:` residue (R20).
- **Export/deploy fixtures** — golden manifests; an approval file bound to a different
  manifest hash must fail; a fake live-client port must abort before any write.
- **JSON5 fixtures** — when a real JSON5 book is obtainable: parse → re-emit → semantic
  equality (not byte-identical; JSON5 has no canonical order guarantee — the test says so
  explicitly), reader must preserve unknown fields and comments.

## 11. Risks

| risk | mitigation |
|---|---|
| Agent fabricates registry ids or mechanics | the binary is the only writer; every id is checked against the pack scan at `validate`; unknown ids are hard findings, never auto-fixed |
| Knowledge drift (stale facts after a pack update) | records keyed by mod@version + sha256; `scan` invalidates by hash, not by timestamp; manifest pins what a project was built from |
| Research noise pollutes knowledge | inbox is quarantined by provenance; pack scan outranks docs outranks agent-inferred; conflicts recorded, never silent |
| JSON5 line guessed wrong without a real book | experimental flag, no fixture → no deploy; the pins stay default |
| Approval theater (agent creates the approval file) | approval is hash-bound to the exact export; SKILL.md forbids it; `review` + diff are presented first; the gate is in the engine, not the prose |
| Helper build breaks across toolchains | deferred to last; vendored source; detect-never-assume; failure is reported, never fatal to the rest of the pipeline |
| Scope creep back toward the Python plan's size | every milestone table row maps to named packages and fixtures; anything without an acceptance row is out (§12) |

## 12. Deliberately out

No LLM/API clients in the binary; no network beyond `verify`'s two GETs to `127.0.0.1`; no
pipeline state machine, worker pools, or scheduler; no global lock server, no telemetry; no
artwork/shop/campaign content (PLAN §3 carries over); no AI-generated Java execution; no
editing of generated skill copies in this repo. `runs/` records are append-only audit
notes, not a workflow engine.

## 13. Definition of done (Phase 2)

Give the agent a NeoForge modpack directory within the pinned pair; run
`init → detect → scan → analyze → (agent research) → generate → validate → review → export`;
receive a portable, validated FTB Quests questbook whose every item reference exists in the
pack; and, after the user approves, a transactional deploy with rollback. Runtime-verified
knowledge (M16) upgrades the facts, but the milestone before it must already produce a
correct book from static evidence alone.
