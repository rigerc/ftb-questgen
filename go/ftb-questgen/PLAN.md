# ftb-questgen — implementation plan

Status: **M9 landed — the Phase-1 plan (M0–M9) is complete** (cutover record:
[../../docs/cutover.md](../../docs/cutover.md)) · target:
FTB Quests for **1.20.1 (Forge)** and **1.21.1 (NeoForge)**
· hosts: **Linux, macOS, Windows**

A single static binary that generates one mod's questline as a **donor book**, merges it
into an existing FTB Quests book, and gates the result offline — with no Python, Node, JDK,
shell, or launcher on the path.

This is the **Phase 1 foundation plan** (M0–M9). [QUESTLINE-PLAN.md](QUESTLINE-PLAN.md)
extends the same module with the whole-modpack questline-agent milestones (M10–M16).

## 0. Why, and what this is not

The Python toolchain does the job, but it is 4.1k lines of glue plus a 26k-line vendored
generator, and the generator's own build path executes ~35 % of it (measured: 195/822
functions, 8,352/23,848 lines). Porting that 35 % keeps the complexity and loses upstream
fixes. So:

> **This is a clean-room rewrite of the toolchain, not of the capability.** AutoQuestGen's
> *code* is not ported and the binary never runs it — but generating quests for mods is a
> core feature, synthesized from the pack scan (`internal/gen`, M7). AAG's behavior, goal
> heuristics, and measured facts are the reference the generator is built from (§1, §0
> reference policy). AutoQuestGen itself stays an optional external draft source, never a
> dependency.

**Reference policy.** The `skill/` scripts and AutoQuestGen are **read as reference, never
ported as code and never depended on at runtime or build time** — the binary must compile,
test and run with neither present. What they are for:

- *Behavior and semantics.* The scripts' findings, fixtures, and decisions (restamp
  stability, donor prep, placeholder resolution, balance flags) define expected behavior;
  the parity acceptance in M2/M3/M8 is measured against them.
- *Fixtures.* `skill/scripts/tests/fixtures/` and the pack-b defect books migrated into
  `testdata/` (the Python fixtures directory was retired at the M9 cutover; the Go test
  suite is the parity record)
- *Pitfalls, not patterns.* Regex SNBT parsing (the pre-FUQ scripts; the current skill
  parses through the vendored FUQ engine instead — Go replaces both with a native parser
  in `internal/snbt`), `pgrep` client detection, shell/venv orchestration are what went
  wrong in Python — each has a named replacement in §4/§6.
  Copy the intent, never the implementation.

Measured facts this plan is built on (from the `pack-b` runs, the Python skill, and the
pinned FTB Quests source below):

| fact | value |
|---|---|
| real FTB ids | signed 64-bit, written `String.format("%016X", id)` |
| ids FTB itself mints | `Math.abs(RAND.nextLong())` → `[0, 2^63)`; 0 and 1 reserved |
| what a bad id does | `Long.parseLong(s,16)` overflows; `parseHexId` returns empty, `parseCodeString` returns 0 → object regenerated |
| real node spacing floor | `max(dx,dy)/min(size) == 1.0` (donors 1.115) |
| overlap threshold that holds | `< 0.75 × min(size)` in both axes |
| decorative image blocks | share ids and x/y, stacked at `0,0` — never nodes |
| stable load check | `GET /quests`, joined on chapter `filename` |
| generated book size (no art, no shop) | ~76 KB |

## 1. Reference sources (authoritative)

Two sources, both pinned. The in-skill references now document the format better than our
earlier prose, and the upstream source settles the remaining questions.

| source | pin | use |
|---|---|---|
| `skills/questgen/references/snbt-format.md` | current skill | SNBT grammar, id format, item-object shapes, localization file layout |
| `skills/questgen/references/tasks-and-rewards.md` | current skill | 12 task types, 12 reward types, required fields per type |
| `skills/questgen/references/styling.md` | current skill | shapes, sizes, themes, color/icon modifiers |
| `skill/scripts/*.py` | working tool (see §0 reference policy) | behavioral reference and parity oracle: lint findings (R1–R20 since the snapshot synced the canonical FUQ skill), layout thresholds, merge/restamp semantics, balance flags, fixtures |
| AutoQuestGen (`work/AutoQuestGen`) | commit `e03fc55639ab8bdeaf7ba9ec936fd2b5a5f8bce6` (per `skill/scripts/bootstrap.sh`) | draft-source reference only; its heuristics and its build path are explicitly not ported (§0) |
| `FTBTeam/FTB-Quests` | tag **`v2101.1.40`** (1.21.1) | `BaseQuestFile`, `QuestObjectBase`, `Chapter`, `Quest`, `Task`, `Reward`, `TranslationKey` |
| `FTBTeam/FTB-Quests` | tag **`v2001.4.22`** (1.20.1) | same, for the inline-text generation |
| `references/ftb-universal-questbook/tools/` | vendored study copy (MIT, gitignored); **adopted by the canonical skill, pin `c9ad273`** | no longer rule candidates: computed ids (`qid.py`), canonical SNBT writer (`snbt.py`), library linter (`validate.py` → R20), server testbed (`testbed.py` → the skill's testbed tier). Settled by the skill's FUQ refactor, see below |
| `references/qbedit/` | vendored study copy (MIT, gitignored) | **Go-native** SNBT parser/encoder (`snbt/`, PEG-generated) and book model (`internal/app/quests.go`): closest existing implementation of M1/`internal/book`; its encoder's normalization is the documented anti-pattern (§1.8) |

**The canonical skill is ahead of this plan.** The questgen skill in the `minecraft`
repo (`.agnostic-ai/skills/questgen`) went through a FUQ refactor (commits P0–P6,
vendoring the engine above at pin `c9ad273`) and has already landed what earlier
revisions of this plan still listed as open or candidate: computed ids on the qid
scheme with the reserved module block (§6.5, §8), R20 silent task types verified
against a live server (§1.7), build-once item manifests (§1.7, §8), the
canonical-writer write policy (§6.2, M5), and a throwaway-server testbed tier
(§1.7, §10). This repo's `skill/` snapshot is now synced to that canonical skill
(`docs: sync skill snapshot from canonical questgen (FUQ P0–P6)`) — the snapshot and the
canonical skill agree, and where a row below understates the skill's current behavior the
skill is the oracle: the row describes what Go must reach, not less.

**Do not use `main`.** It is the MC 26.1 line (mod version 10) and has moved on from the
format we write; it is useful only to see where the format is going.

What the pinned source settles, and what it corrected in the earlier plan:

1. **`BaseQuestFile.VERSION == 13` at *both* pins.** The earlier "v12 for 1.20.1, v13 for
   1.21" assumption was wrong. The difference between the generations is **where text
   lives**, not the file version: 1.20.1 has no `translation` package and keeps `title` /
   `description` inline; 1.21.1 moves them to `lang/<locale>.snbt` and *migrates* inline
   values it still finds. So format detection is **structural**: a `lang/en_us.snbt` with
   `chapter.*` / `quest.*` keys means lang-style; otherwise inline-style. `--format auto`
   must look at the files, not only the number.
2. **Ids.** Generation is `Math.abs(RAND.nextLong())` — every id FTB mints is `< 2^63`, and
   `0` / `1` are skipped. Parsing is `Long.parseLong(s, 16)`; overflow is swallowed
   (`parseHexId` → empty, `parseCodeString` → `0`), which is precisely why a high-bit id is
   regenerated instead of rejected. Our minting must produce `[2, 2^63)`, and `ids.Parse`
   must reject `>= 2^63`.
3. **Translation keys are a closed set.** `TranslationKey` is exactly `title`,
   `quest_subtitle`, `quest_desc`, `chapter_subtitle`. Titles are strings,
   `quest_desc`/`chapter_subtitle` are lists. There is **no `task.<id>.title` key** — task
   titles are inline fields. (The old Python upconverter wrote `task.*` keys; that path is
   gone.)
4. **The game rewrites books it disagrees with.** `fileVersion != VERSION → markDirty()`, so
   opening an old book in a newer FTB silently rewrites it on exit. A tool that writes a
   format the pack's FTB does not use will be "fixed" by the game, not by us.
5. **The game renames case-colliding chapter files** (`checkAndFixFileCase`). We error
   instead — explicit beats silent rename.
6. **`parseCodeString` accepts `-` and a `#`-prefixed id** as "no id". The parser must
   tolerate both forms on read and never emit them.
7. **Facts from the vendored ftb-universal-questbook tools.** Originally candidates; the
   canonical skill's FUQ refactor has since verified the load-critical ones against a
   real server and adopted them (the bullets marked settled below) — the unverified
   remainder still needs a check against `v2101.1.40` / `v2001.4.22` before relying on it:
   - **Unknown item ids load "successfully".** FTB substitutes a placeholder (barrier
     block) and carries on; the error is logged by `minecraft/ItemStack`
     (`Tried to load invalid item: '…'`), not by FTB Quests, so the book still reports a
     happy quest count. Consequence: `verify`'s two GETs cannot catch a typo'd item. The
     settled offline defense is checking *book* item refs (not just spec items) against
     an **item-id manifest built once per pack** — lang keys + recipe results from the
     jars themselves, the dotted-namespace trap handled; the canonical skill's
     `manifest.py build/check` wraps FUQ's `extract_item_ids.py` — instead of
     re-scanning jars on every check. Unknown ids are **WARN**, never hard: a lang-key
     manifest is a proxy for the registry, not the registry (the skill's merge
     `--validate-items` refusal is the deliberate strict case — a cross-pack donor full
     of unknown ids was scanned from the wrong pack). `internal/pack` gets a manifest
     build/check mode in M7 (§8); the live backstop is the testbed tier below.
   - **Display text goes through FTB Library's text parser at render time.** `&` followed
     by whitespace or an unknown code errors in-game ("Invalid formatting! You must escape
     whitespace after & with \&") and `{` opens a substitution; nothing fails at load and
     nothing appears in the log. Our R17 only flags `&` before an alphanumeric, so
     `"Mining & Caving"` passes it today. Candidate rules: extend R17 (or add R17b) for
     unescaped `&` and `{` in display fields.
   - **`stage` tasks become uncompletable — settled, not a candidate.** FTB accepts the
     type and silently rewrites it to `type: "custom"`, verified against a real server
     (FUQ's `validate.py`; the canonical skill ported it into `snbt_lint.py` as **R20**:
     `stage` is HARD, `location` is WARN — it works but pins the quest to fixed
     coordinates in one world). Go lands the same rule as R20 in M6.
   - **Writer policy differs, deliberately — and has converged.** Their `snbt.py`
     canonicalizes on write (keys sorted, primitives inline ≤ 96 chars, `{ }`/`[ ]` with
     the inner space) because FTB re-serializes alphabetically on in-game edit. The read
     path is unchanged — our re-emit must be byte-identical before any edit (M1) — but
     the write path now follows FUQ: **files the tool touches are normalized through the
     canonical writer** (the canonical skill routes every write through `snbtio` for
     exactly this reason: the game's first in-game edit of a touched file produces no
     whole-file diff), while **untouched files stay byte-identical**. Newline policy is
     the one thing FUQ does not carry: keep each file's dominant ending (§6.4).
     Decision recorded in §6.2 and the M5 row.
   - **The testbed tier is settled and adopted.** The canonical skill's `testbed_gate.py`
     boots FUQ's throwaway NeoForge server — portable JDK + server under `work/`, nothing
     system-wide, `--accept-eula` explicit, ~700 MB one-time — on a copy of the book and
     fails on `Tried to load invalid item` log lines or a quest count different from the
     book on disk. It is the one check that catches the typo'd-item load class above in a
     live modded boot, which is exactly what Go's `verify` (two GETs) cannot do; it is
     not ported into the binary and never runs in the Go test matrix (§13), but the
     cutover keeps it as the live-check tier (M9, §12).
8. **Candidate facts from the vendored qbedit Go implementation.** Same status as §1.7:
   settle against the pins before relying:
   - **Text shapes (inline style):** quest `subtitle` is always a plain string, never a
     multi; chapter `subtitle` is a list; `description` may be a string or a list and is
     written back as a list. (qbedit's `NewQuest`/`Sync` special-case exactly this.)
   - **Title fallback precedent:** a quest without a title displays as its first task's
     item id (`GetTitle`). Corroborates §8's templated-titles generation and is a fair
     display fallback for the emitter/lint's unnamed-quest handling.
   - **`order_index` semantics:** ungrouped chapters and groups interleave by
     `order_index` (`buildTopItems`); group members sort by `order_index`. Reference for
     `internal/merge`'s order bumping and the emitter's canonical ordering.
   - **What an encoder without suffix round-trip loses:** qbedit's encoder sorts keys,
     writes compounds inline (`{ a: 1 }`), and drops `L`/`d`/`f` suffixes on write
     (`128L` → bare `128`) — a value-preserving but not byte-preserving, not
     type-preserving round-trip. Fine for an editor that rewrites whole files; exactly the
     failure modes M1's acceptance (byte-identical re-emit, unquoted longs survive,
     unknown fields in order) exists to prevent. Its `snbt.peg` grammar and
     `snbt/test_rt*.snbt` fixtures are M1 study material; the fixtures now live in `testdata/snbt/`.

## 2. Goals

- **Native output for the target style.** 1.21-style books get lang keys from the start;
  1.20-style books stay inline. No upconverter step in either direction.
- **Generation is core.** The binary synthesizes quest content for mods from the pack scan:
  recipe/item/tag data becomes a draft spec — progression DAG, tasks, reward objects (item
  rewards from the pack scan, the AAG xp-fallback curve, a lean/standard/generous scale;
  §8), dependencies.
  AutoQuestGen's *approach* is a reference (§0 policy); its code is not ported and not run.
- **Specs are the reviewable artifact.** `generate` emits a spec per mod, not a book; a
  human reviews and edits it before anything touches a live book. Structural text (titles,
  subtitles) is templated from item names; flavor prose is emitted as placeholder tokens
  that the lint flags (WARN) until authored by a human or an LLM.
- **Deterministic.** Same spec + same pack + same seed ⇒ byte-identical book. No map-order
  output, no time-dependent content, no unseeded ids.
- **Portable.** One binary per GOOS, no shell-outs, no launcher assumptions, no POSIX-only
  calls, no fixed paths. §4 is a contract, not an aspiration.
- **Gates in the binary.** Lint, geometry, reward balance and load verification are
  subcommands, so the same rules run in CI and in an agent session.

## 3. Non-goals

- GUI, artwork library, shop chapter, campaign arc, authored scenarios, decor.
- Transcript harvesting or the curated `moddb/` signals.
- Generating flavor prose. The generator emits placeholder tokens for description text;
  it never invents prose.
- In-game automation (world creation, camera, screenshots). `verify` is two HTTP GETs.
- Editing a book while the game holds it: the tool refuses and says so.
- Generating themes. Themes are consumed (validated), not invented.

## 4. Portability contract

The Python tool assumed Linux: `bash`, `pgrep`, `grep`, symlink scan dirs, `~/.local/share`
paths. Every one of those is replaced by a portable primitive, and each rule is testable.

| concern | rule | why |
|---|---|---|
| **OS matrix** | `CGO_ENABLED=0`; release for `windows/amd64`, `darwin/{arm64,amd64}`, `linux/{amd64,arm64}` | static binary, no toolchain at runtime |
| **no shell** | never `os/exec`; CI greps for it | a shell is the least portable dependency there is |
| **live-client check** | probe `127.0.0.1:<port>` from `runtime.json` with a short `net.DialTimeout`; treat an open port or a `runtime.json` younger than 120 s as "game running" | `pgrep` does not exist on Windows; the port is the real signal |
| **temp space** | `os.MkdirTemp("", "ftb-questgen-*")`, removed on exit and signal | `TMPDIR`/`%TEMP%` differ |
| **paths** | `filepath` joins/cleans everywhere; no hard-coded `~`, `/tmp`, or launcher dirs; inputs are only `--book`, `--mods`, `--out`, `--kubejs` | Prism, MultiMC, Trident, CurseForge, Modrinth App, vanilla all differ |
| **atomic writes** | write `file.tmp-<rand>` in the **same directory**, then `os.Rename` (replaces on Windows, fails across filesystems) | a half-written chapter is a broken book |
| **symlinks** | never required; read jars directly, materialise a scan dir by copy or hardlink | Windows symlinks need privileges |
| **case-insensitive FS** | chapter filenames unique case-insensitively; a collision is a hard error; sort by raw bytes | macOS/Windows merge `Foo.snbt` and `foo.snbt`; FTB renames them itself |
| **newlines** | explicit `\r\n`/`\n` bytes; never `fmt.Fprintln` for book files; goldens pinned with `.gitattributes -text` | `autocrlf` would corrupt byte-identical tests |
| **locale/time** | `sort.Strings` (byte order), UTC `RFC3339`, no localised formatting | determinism must not depend on `LANG` |
| **long paths** | keep `--out` under the profile on Windows; use `\\?\` internally past 259 bytes | MAX_PATH still bites |
| **launcher** | none assumed: a **book dir** and a **mods dir** in, files out | |
| **book style** | detect lang-style vs inline-style from the files; `--format auto\|1.21\|1.20` (default auto) | §1.1: the version number is 13 for both |
| **network** | only `verify`, only `127.0.0.1`, only when asked | no beacons, no telemetry |
| **config** | flags > env (`FTBQ_*`) > defaults; no config file required | works from a fresh terminal anywhere |

`doctor` is the portability probe: OS/arch, Go version, book dir writable, style detected
(lang/inline), id sanity of an existing book, which bridge port answered.

## 5. Architecture

```
cmd/ftb-questgen/        CLI: subcommand dispatch, flag parsing, exit codes
internal/snbt/           tokenizer, parser, writer; document model preserving unknowns
internal/book/           chapters, quests, tasks, rewards, reward tables, groups, lang; load/save
internal/style/          lang-style vs inline-style detection, text placement
internal/ids/            computed qid allocation (§6.5/§8), seeded sha256 mint/restamp, safe repair
internal/schema/         task/reward type registry + required fields, shape names
internal/spec/           spec schema, decode, validation, item-id resolution
internal/pack/           jar scanning: items, recipes, tags, nested jars; item-id manifest build/check (§8)
internal/gen/            generation: recipe/item graph -> draft spec per mod
internal/layout/         DAG → coordinates; geometry checks (overlap/orphan/bounds)
internal/gates/          lint rules R1–R20; findings type shared with layout
internal/balance/        reward review (counts, crate naming, value spread)
internal/emit/           book → SNBT + lang (canonical field order)
internal/merge/          select chapter, restamp, prune, group reuse, order_index, backup
internal/verify/         disk-vs-live reconciliation over the bridge HTTP API
internal/fsutil/         atomic write, newline detection, case-collision check, temp dirs
testdata/                fixture books (CRLF, LF, mixed), specs, golden outputs
```

Dependencies: **stdlib only** for M0–M7. `gopkg.in/yaml.v3` arrives in M8 and only for spec
decoding. No CLI framework (stdlib `flag` per subcommand), no logging framework.

### Data model (sketch)

```go
type Book struct {
    Style    style.Kind        // Lang or Inline
    Chapters []Chapter         // ordered by filename (byte order)
    Tables   []RewardTable     // quests/reward_tables/*.snbt, same order
    Groups   []Group
    Lang     map[string]LangValue
    Data     DataSettings
}

type Chapter struct {
    ID, Filename, Title, Group string
    Icon   string
    Order  int
    Images []Image             // preserved, never counted as quests
    Quests []Quest
}

type Quest struct {
    ID, Title, Shape string
    Size, X, Y       float64
    Tasks    []Task
    Rewards  []Reward
    Deps     []string          // ids inside the chapter
    Desc     []string          // lang-style: emitted to lang; inline-style: stays here
}

type RewardTable struct {
    ID          ID
    Title       string
    LootSize    int
    EmptyWeight int
    Rewards     []Reward          // weighted entries, same shapes as quest rewards
}

type LangValue struct { String string; List []string }  // title | subtitle | desc
type ID uint64                                          // never built without ParseID
```

`ids.ID` is a distinct type so the 2^63 rule cannot be violated by accident:
`ids.Parse(string) (ID, error)` rejects `>= 2^63`, `ids.New(seed)` mints in `[2, 2^63)`.
Computed qid ids (§6.5/§8) satisfy the same rule by construction — the marker byte `7B`
keeps them positive — and are built through the same type.

## 6. Core decisions

1. **Parse SNBT properly.** No regex over book files. The parser must round-trip real books:
   unquoted decimal longs (`table_id: 2492709722703021786L`), empty arrays written `[ ]`,
   tab indentation, escapes, `-`/`#`-prefixed "no id", unknown fields preserved in order.
2. **Canonical output, two regimes.** A re-emit of a parsed book is byte-identical
   *before* any edit (the M1 acceptance test) — parsing never silently normalizes. Files
   a command *touches* are written through the canonical writer with **alphabetical key
   order**, matching FTB's own re-serialization on in-game edit, so the game's first save
   of a touched file produces no whole-file diff (the canonical skill normalizes every
   write through the FUQ writer; FUQ's writer is the reference, its newline handling is
   not — §6.4). Untouched files stay byte-identical, always (the M5 contract).
3. **Text placement follows the book's style**, not a flag default: lang-style books get
   `lang/<locale>.snbt` keys from the first write; inline-style books keep inline text.
4. **Line endings are data.** Per file, not per line: each file keeps its dominant
   ending (the canonical skill's `snbtio` policy — FUQ dumps LF, FTB writes CRLF, and a
   mixed book gets rewritten line-by-line on the game's next save); content written into
   a file converges to that file's ending; never leave a mix.
5. **Ids, two schemes.** *Generated content* uses the **computed qid scheme**
   (`7B MM CC TT AAAA BBBB`, FUQ's `qid.py`; the skill's `fuqids.py`): ids are derived
   from where the object sits — module, chapter slot, type, owner, index — with
   **modules 0x70–0x7F reserved for generated content**, so a generated id can never
   meet a FUQ library module, another pack's content, or a hand-minted random id, and
   renumbering is **conservative**: an id already correct for its module/chapter/slot
   is kept, so a re-merge or a grown chapter renumbers only what moved and player
   progress (keyed on quest ids) survives. The full allocation rule is in §8; M4
   (spec/emit) and M7 (gen) mint generated ids this way. The **seeded sha256 path
   stays** where the skill keeps it: whole-book restamps and restamping foreign
   donors that are not on the scheme — `New(seed)` = `sha256("key\x1fseed")`, first 16
   hex, sign bit masked, bumped out of `{0,1}`; `Restamp(old, seed)` = the same over
   `key:old`, so a re-run is stable and distinct per key (`restamp_book.py --seed` is
   the reference; `--module` is the computed path).
6. **Geometry is the layout oracle.** The emitter places nodes from the DAG
   (`x = depth × 2.2`, siblings `2.2` apart) and runs `layout` on its own output; a hard
   finding fails the build.
7. **Specs are data.** JSON in M4, YAML in M8. Unknown keys are errors.
8. **No silent success.** Every gate returns findings; non-zero exit on hard findings;
   `--allow-findings` is explicit. A clean lint is never proof of a loadable book — see M9.
9. **Backups outside the book**, UTC timestamped, numeric suffix on collision; `data.snbt`
   is never written by `merge`.
10. **Verify is two GETs**, joined on `filename`; report missing / re-id'd / blank title /
    group fallback / quest-count / extra. Verify cannot see typo'd item ids (§1.7: FTB
    substitutes barrier blocks and the load stays happy) — that is the manifest-backed
    item check's job (§1.7, §8), not verify's.
11. **Style adapters, not forks.** `internal/style` exposes detection plus per-style text
    encoding; the model is style-neutral. A later format is an adapter.
12. **Generation emits specs, never books.** `generate` → spec → human review → `build` →
    book. There is no path from the pack scan to a mergeable file that does not go through
    a reviewed spec.
13. **Reward tables are files too.** `quests/reward_tables/*.snbt` load into the model and
    round-trip like chapters. A table id obeys the same `[2, 2^63)` rule — FTB regenerates
    bad table ids exactly like quest ids, taking every `table_id` ref with it. A table
    never moves without the quests that reference it; refs are resolved, not re-stamped.

## 7. Milestones

| # | scope | acceptance |
|---|---|---|
| **M0** | module, CLI surface, `version`, `doctor`, CI matrix, `.gitattributes` | `go build/vet` clean on linux+windows+darwin; `GOOS=windows CGO_ENABLED=0 go build` succeeds; unknown command exits 2 |
| **M1** | `internal/snbt` + `internal/book` + `internal/fsutil` | parse every chapter of a real **CRLF** 26-chapter book **and its `reward_tables/` files** and re-emit **byte-identical** on all three OSes; `-`/`#` ids tolerated; unquoted longs survive; case-collision fixture errors. Landed: trivia-preserving document model (every whitespace/comment/comma run stored verbatim, incl. file-level lead/trail trivia); round-trip goldens in `testdata/` (host-crlf, donor, merged, inline, qbedit `test_rt*.snbt`, edge LF+CRLF). The 26-chapter book itself is not committable; the largest real chapter here is qbedit's `test_rt.snbt` plus the CRLF fixture book. The parser also preserves the merged-book lang artifact's stray commas/comments verbatim. |
| **M2** | `internal/ids` + `internal/gates` R1–R13 | lint reproduces the Python findings on the same fixtures — R8 resolves `table_id` / `reward_table:` refs against `Book.Tables`, so M1 must load them; high-bit id is hard; `ids.Parse` rejects it; minting never yields 0/1; CI grep finds no `os/exec`. Landed: `ids` is a distinct ID type — `Parse` rejects `>= 2^63` as an error (never a wrapped value) and rejects the `-`/`#` no-id forms (documented there: the book layer normalizes both to `""`, settling the M1 open question); `New(key, seed)` = sha256 over `"key\x1fseed"` bumped out of {0,1} (FTB's minting domain; Python's `new_id` only lifts 0→1 — divergence noted, p ≈ 2⁻⁶²), `Restamp(old, key, seed)` hashes `"key:old"` so the restamped goldens reproduce byte-for-byte (pinned against `restamp_book.py` vectors); `gates` implements R1–R13 with the `Finding` type shared with layout. Parity: host-crlf, merged, inline exact; donor exact except the three Python findings caused by its ±7-line `image:`-proximity false positive (documented in `TestParityDonorBook`); R6 resolves real quest-level cycles (the Python chapter-stem graph cannot — `TestDefectFixtures/r6` proves it). Twelve one-book-per-rule negative fixtures in `testdata/books/defects/`, each run through the Python oracle before the Go expectation was written. |
| **M3** | `internal/layout` | `layout` finds 0 hard on the real book and 3 test donors; synthetic overlap/stacked/orphan fixtures fail naming both ids. Landed: `CheckBook`/`CheckChapter`/`CheckDir` reuse `gates.Finding` with rules L1–L10 mirroring the canonical skill's `layout_check.py` (L1 overlap `< 0.75×min(size)`, L2 stacked, L3 bounds, L4 orphan WARN, L5 long edge WARN, L8 image adrift WARN, L9 line-under-node WARN, L10 redundant dep WARN, shadowing L9); `Place`/`Tiers`/`Nodes` implement `layout_fix.py`'s tiered scheme (tier = longest-path depth, column = tier, stable rows + barycenter sweeps, cycle-safe) — placement parity pinned against a 29-quest/11-tier golden, and placed output passes the geometry gate (the §6.6 emitter contract). Read-only checks + placement function; writing `x`/`y` through the trivia-preserving model is the emitter's job (M4). Deferred: L6 title overflow (cosmetic), L7 (needs the M7 item index); documented deltas: `quest_links` not nodes, lowercase-hex ids counted (the oracle's regex skips them), `default_hide_dependency_lines` read as a parsed bool. Fixtures: `testdata/layout/` (8 synthetic chapters), `testdata/books/qbedit-grid` (real 29-quest grid). |
| **M4** | `internal/schema` + `internal/spec` + `internal/style` + `internal/emit` | a 20-quest spec builds a donor book; the **12 task** / 12 reward types from the reference are modelled with required fields (the pinned file has 12 task-type headings — §1's "11" undercounted and is corrected here) — item rewards carry `count`/`random_bonus`/object-form items, `auto`/`team_reward` pass through, quests may carry authored `tables:` blocks and named `table:` refs; the emitter writes `reward_tables/`; generated ids are computed qids on the §8 scheme (module from the spec, reserved block 0x70–0x7F); output lints and lays out clean; both style fixtures load. Landed: `internal/qid` (computed-id port; vectors pinned against the vendored `qid.py`/`fuqids.py`, rewards allocate from base 10 ⇒ first index 11; conservative renumbering exposed for M5), `internal/schema` (registry pinned to a committed copy of the reference markdown, bidirectional coverage test), `internal/spec` (strict JSON decode, unknown keys are errors, validation idempotent, cross-chapter dependencies allowed — documented divergence from FUQ's same-chapter module rule), `internal/style` (structural lang/inline detection + per-style encoders), `internal/emit` (canonical field order, closed TranslationKey set, table ids CC=00 module-wide, `table_id` signed-long form; build gate = zero hard R1–R13 + L1–L10 findings on its own output), `snbt` canonical writer + `NewFloat`, R9 WARN for `TODO:<key>` prose, `build` CLI subcommand (`--spec --out --format auto|1.21|1.20 --module`), goldens in `testdata/golden/build/{lang,inline}` (byte-identical, no seed). Table-entry item payloads normalize to the FUQ object form even when the spec uses the string form (quest rewards keep the authored form). |
| **M5** | `internal/merge` | one command merges into a copy of the real book: CRLF preserved, group reused by title, `order_index` bumped, `data.snbt` untouched, backup written, re-merge refused; refuses while the bridge port answers. Table-aware: referenced donor tables copy in id-preserving (same id + same content reuses, same id + different content is a hard error), unreferenced ones are dropped and reported, the result lints clean incl. R8; a qid-scheme donor keeps its ids (conservative renumbering only, §8), a foreign donor is restamped on the seeded path; untouched files byte-identical, touched files (merged chapters, groups, lang) converge to the canonical writer's alphabetical-key output (§6.2). Landed: `merge` CLI (`merge <book> <donor> --out <dir> [--only|--chapter|--title] [--seed] [--force] [--dry-run]`; exit 3 = live client, typed `ErrLiveClient`); selection (stem/filename-field/title, `--title` regex, default all); group reuse by normalized title incl. inline-book group titles; per-group `order_index` ceiling+1; backups `<out>.pre-merge-<UTC>[-n]` outside the book (pre-merge bytes + donor chapters), suffix on collision; live check = PLAN §4's port probe + 120 s `runtime.json` freshness (local `net.Listener` fake in tests, no `os/exec`); table semantics: same id + same PARSED content reuses (canonical-writer comparison, not bytes), same id different content hard, target-only table refs resolve against donor ∪ target (donor-lint R8 deliberately skipped for them — dangling still refuses), unreferenced dropped + reported, `table_id` longs never restamped; id matrix: reserved-block qid donor → `qid.ChapterRemap` conservative (identity when already correct), foreign donor → sorted `ids.Restamp` with `--seed` required, table ids uids on both paths; lang: existing keys win, merged ids/groups re-keyed per style, inline target drops donor lang keys + reports (no upconverter). Companion M1 bug fixed: single-digit unquoted ints were `KindIdent` in the snbt classifier — `order_index: 0` was unreadable; golden merge committed byte-identical. Documented deltas from the oracle: collision check excludes group ids the join step legitimately reuses; `--only` warns on unknown names; default selection is all donor chapters. |
| **M6** | `internal/gates` R14–R20 | known task/reward types with required fields (R14), `data.snbt` schema (R15), custom rewards ↔ KubeJS with `--kubejs` (R16), color codes (R17), unnamed group/chapter titles (R18), crate rarity naming (R19), **R20 silent task types** (settled, server-verified: `stage` is HARD — FTB silently rewrites it to `type: "custom"` and the quest can never complete — `location` is WARN; ported from FUQ's `validate.py` via the canonical skill, §1.7); `--strict` promotes the warn rules; the TODO-prose flag rides R9 (templating residue), not a new number — R20 is taken; the unescaped `&`/`{` display rules stay candidates (§1.7) until pinned. Landed: R14–R20 in `gates.m6.go` (R14 reads `internal/schema`'s registry — the 21-name set pinned == the oracle's `KNOWN_TYPES`), `LintBookWith`/`LintOptions` (`--kubejs` dir semantics: `<dir>/server_scripts` walked, missing degrades to the oracle's cannot-fire state), `BlockingFindings(findings, strict)` (strictness is a property of the run; CLI wiring lands with the lint subcommand in M8); seven oracle-recorded defect fixtures (r14–r20, r16 with its own KubeJS script). Four documented divergences, each test-pinned: R16 known-set extended with ids R16 itself collects (the oracle false-flags handlers bound to in-book rewards — verified on the r16 fixture), R18 is style-aware (the oracle hard-flags inline-style groups carrying real inline titles), R20 is task-scoped (the oracle also flags the legal stage *reward* type; the emitter's goldens contain exactly that), R14/R15 line coordinates come from a lexical index (the doc model keeps no offsets; single-line compounds get line 0, as the oracle's regex does). Forced companion fix: the emitter now titles chapter groups through the style encoder (chapter-title fallback) — the R18 gate made the M4 lang golden untitled; goldens regenerated. |
| **M7** | `internal/pack` + `internal/gen` (§8) | `scan` indexes 284 jars incl. one nested (`META-INF/*/mod/*.jar`) on all OSes without symlinks; `spec check` warns on an item the pack lacks (WARN per the §1.7 manifest decision); `pack manifest build` produces a manifest for a fixture pack that `spec check` and merge item validation read instead of rescanning jars; `generate` produces draft specs for 3 content mods that pass `spec check` (prose warnings only) and build into books with zero hard lint/layout findings; regeneration byte-identical; golden spec from a fixture jar. Landed: jar content scanning in `internal/pack` (lang keys via FUQ `extract_item_ids.py`'s dotted-namespace rules, datapack recipes with tag ingredients and third-mod gating `mod_loaded`, nested-jar recursion, deterministic byte-order iteration; zip via archive/zip); build-once item-id manifests (`pack manifest build <mods> -o items.json`, FUQ JSON shape, manifest-first checking with jar-scan fallback, unknown ids WARN-only); `internal/spec` gains Encode + ItemRefs (gen's output is a spec file); `internal/gen` implements §8's graph rules mirroring the FUQ `derive_chapter` oracle: depth = min over alternatives with in-stack ⇒ root, cheapest-recipe choice, reciprocal storage-pair pruning, cross-mod links first-class, cycles hard errors naming the cycle, non-item nodes → checkmark tasks, ubiquitous-intermediate dedup deferred to --density/--max-depth shaping (documented divergence: no variant-family collapsing — §8 has no collapsing rule); rewards per 4vq.5: item rewards from the scan, xp fallback curve `50+25×chapterIndex`, `--reward lean|standard|generous` with scale goldens whose byte-diff is limited to scaled amounts; CLI: `scan [--mods]`, `generate --pack --mod [--density --max-depth --module --reward]`, `spec check <spec> [--items --mods]`, flags-after-positional via a pre-parser, exit hooks testable without subprocesses. Real-pack spot check (read-only, uncommitted): pack-b-oritech mods — 265 mods, 307 outer + 347 nested jars, 21,033 items, 27,511 recipes, 2,679 tags; `generate --mod oritech` → 14-quest draft spec passing `spec check` on manifest AND live scan, building with 0 hard findings. Known gaps (documented): vanilla ids with no recipe/lang evidence warn as unknown (no vendored vanilla snapshot; WARN-only), `--density` trimming may orphan a prerequisite mid-chain (warns; a hub-and-spoke trim is a possible polish). |
| **M8** | `internal/balance` (§9), `internal/verify`, YAML specs, `--json` everywhere | `balance` reports the §9 metrics and the five flags, exits 0 by default, reproduces the Python findings on the same book; `verify` reproduces the Python findings from a recorded `GET /quests` payload; every command emits JSON. Landed: `internal/balance` (§9 metrics: per-quest reward counts, xp/xp_levels separate with per-chapter/depth/median, item distribution + stack-scale, table reports with `referenced_by` (which the oracle lacks), mix shares + explicit command rewards; flags: xp outlier (≥4×/≤¼× median, ≥4 xp rewards for stability — parity pinned from a recorded oracle run at 400 xp = 4.57× of 87.5), item outlier, stingy table, duplicate reward, xp curve (actual chapter total vs the generator's own curve × scale, inside tolerance — 4vq.6), command reward; "empty quest" is counted, never flagged (§10's parenthetical); exit 0 whenever a report was produced, `--strict` → 1, never in the merge gate; golden metrics JSON for three fixtures); `internal/verify` (two GETs joined on `filename`, oracle statuses ok / re-id'd / blank title / group fallback / quest count / extra, by-title→by-id fallback order verified against `verify_load.py` over the same payloads; recorded-payload tests, local-listener fetch test, exit 0/1/2); `internal/bridge` (the hoisted live-client discovery: `FindRuntimeJSON`/`ReadConfig`/`Discover`; merge delegates to it — M5's open question resolved); `internal/rewardpolicy` (the ONE shared policy: §9 defaults, overlay decode, `ScaleMult` for lean/standard/generous; gen consumes it — 4vq.6 symmetry, goldens unchanged); YAML specs via `gopkg.in/yaml.v3` (M8's one dependency; YAML twins decode `DeepEqual` and build byte-identically to their JSON twins; stricter than YAML where it is looser: duplicate keys, non-string keys, second documents error); `lint`/`balance`/`verify` CLI with `--json` (struct field order = key order, 2-space indent, no HTML escaping; exit codes per §6.8). Documented divergences: Go names object-form items where the oracle's regex prints `?`; the xp-curve flag fires on any book read under the default policy (hand-authored books flag by design — report-only). |
| **M9** | parity + cutover | generate/build/merge/verify/balance pass on 3 mods in both styles; generated specs for a mod produce byte-identical books across reruns and OSes; SKILL.md points at the binary; Python tree marked legacy; the testbed gate (§1.7) stays the live-check tier for generated books — Go `verify`'s two GETs do not replace it. Landed: the end-to-end pipeline (generate → spec check → build → lint → layout → balance, plus merge into committed target books) passes on three committed-fixture content mods × both styles in `cmd/ftb-questgen/m9_test.go` — gemworks (crafting/smelting chain), weaveworks (tag recipes), clockworks (`mod_loaded`-gated on a gearworks jar; cross-mod prerequisites) — with byte-identical generate/build reruns, zero blocking lint, zero hard layout, zero-flag balance, and merged results passing all gates. Real-pack parity on pack-b-oritech (oritech, farmersdelight, buildinggadgets2; modules 0x71–0x73 — 0x70 is consumed by the pack's own generated chapter), both toolchains, recorded in `docs/cutover.md` (§2): merges converge on the same group ids, per-chapter quest counts agree with the FUQ parse (851; the Python `balance_report` regex undercounts at 837), Go reads recipes the oracle cannot (buildinggadgets2: 16 real quests vs 2 checkmark stubs), and draft selection diverges where documented (variant collapsing, cap semantics). Three gaps found and fixed on the way: `layout` CLI wired, merge backup tolerates a target without `chapter_groups.snbt`, and the gen depth pass pinned to byte order (map-order memoization made real-pack generation pick different quest sets per run — `TestStoragePairDepthPinnedByteOrder`). Cutover artifacts: `docs/cutover.md` + `docs/cutover/SKILL.md` (the replacement skill text; the canonical minecraft skill dir is read-only from this repo — the orchestrator applies it upstream), `skill/SKILL.md` legacy banner; `verify_load.py` retirement (after one release) and the testbed gate's role are §12's remaining user steps. |
| **QL2–QL6** | the second emission target: **Questlog** (Infernal Studios 3.6.0, pinned in `testdata/references/questlog-format.md`) | plan, decisions and acceptance in [QUESTLOG-PLAN.md](QUESTLOG-PLAN.md) — spec `target` marker + per-target schema registry (FTB path byte-identical), canonical JSON emitter (`internal/emit/questlog.go`, quest id = file path, byte-stable round-trip), dependency lowering + cycle/reachability (`internal/progression`), QL1–QL10 gates with schema-driven QL2 (`santhosh-tekuri/jsonschema/v6`, embedded `schemas/questlog/`), `build --target questlog` staging output, `lint --target questlog` (exit 3 on a `quest_complete` cycle), and the four FTB-only commands refusing a staging tree. A clean QL lint is weaker proof than the FTB lint+verify pair — Questlog has no HTTP surface; the lint footer says so. Landed end to end: `testdata/specs/questlog/valid.json` → `build --target questlog` → byte-identical to the `testdata/questlog/valid` golden → lints clean (`TestQuestlogBuildCLIEndToEnd`). Deferred: Q7 (Questlog-target `generate` + optional `convert`). |

Each milestone is shippable on its own and leaves `go test ./...` green on the CI matrix.

## 8. Generation (M7)

`ftb-questgen generate --pack <mods> --mod <modid> [--out spec/] [--density N]
[--max-depth D] [--module 0x70]`

Generation is a **pack-scan → spec** compiler, and a spec is always its output — never a
book. A human reviews the spec before `build` touches anything mergeable. Everything here
is deterministic: same pack + flags + module ⇒ byte-identical spec (recipe iteration in
registry-name byte order; ids are computed from position, not minted from a seed — see
**Ids** below; `--seed` remains the merge-side flag for restamping a *foreign* donor).

**Ids.** Generated chapters, quests, tasks and rewards get **computed ids on the FUQ qid
scheme** (`7B MM CC TT AAAA BBBB` — the scheme `fuqids.py` computes and the parity oracle
now produces), not seeded-random ones:

- byte 0 is the constant marker `7B`, so every id's first hex digit is ≤ 7 and
  serialises as a clean positive long — the R13/`ids.Parse` domain by construction;
- `MM` is the module number; generated content claims the reserved block
  **0x70–0x7F** (one module per generated chapter line, `generate --module`, default
  `0x70`), so generated ids can never collide with FUQ library modules (low numbers),
  another pack's content, or a hand-minted random id;
- `CC` is the chapter slot within the module (`00` = module-wide);
- `TT` is the object type, stable codes: chapter `02`, quest `03`, task `04`,
  reward `05`, chapter_group `01`, reward_table `06`;
- `AAAA` is the owner (the quest's number within the chapter; for tables and groups,
  the table/group number), `BBBB` the index within the owner — rewards start at
 **base 10** — rewards allocate from index 11 onward, so a reward id is visually distinct from its quest's task ids.

Renumbering is **conservative** (FUQ's `import_chapter.py` rule, the skill's
`chapter_remap`): an id already correct for its module/chapter/slot is kept, so
re-merging the same donor or growing a chapter renumbers only what moved — and player
progress, keyed on quest ids and `quest.<id>.*` lang keys, survives. Chapter-group and
reward-table ids are module-wide (`CC = 00`); a quest's `table_id` long is the table
id's signed-long form. The seeded sha256 path (§6.5) does **not** mint generated ids —
it stays for whole-book restamps and foreign (non-scheme) donors, exactly the split the
skill ships between `fuqids.py` and `restamp_book.py --seed`.

**The recipe graph.** `internal/pack` already scans items, recipes and tags. On top of
that:

1. Every craftable item is a node; a recipe adds edges from its ingredients.
2. Uncraftable prerequisites (ores, gems, mob drops) become their own quests.
3. An item's quest depends on the quests for everything it cannot itself craft — chains
   (ore → ingot → plate → machine) come out of the graph, not of heuristics.
4. Ubiquitous intermediates (glass, paper, redstone, sticks) are deduplicated into
   chapter-level prerequisite quests instead of per-item chains.
5. Cross-mod links are first-class: a machine requiring iron ingots depends on the iron
   quest rather than duplicating one. A cycle in the graph is a hard generation error.

**Item manifests.** The typo'd-item defense (§1.7) runs on a **build-once item-id
manifest**, not per-check jar rescans: `pack manifest build <mods> -o items.json` writes
one manifest per pack (item ids from lang keys + recipe results, the dotted-namespace
trap handled — the skill's `manifest.py` wrapping FUQ's `extract_item_ids.py` is the
reference), and every item check — `spec check`, merge item validation, the lint's
unknown-item warnings — reads it first (flag/env override; the live jar scan stays the
fallback, and the check says which source ran). Unknown ids are **WARN** (§1.7).

**Tasks and rewards.** Task type follows the recipe: crafting → `item` of the result;
tag-scoped recipes → an `item` task with the tag's alternatives; smelting/cooking chains →
observation or item of the intermediate.

**Reward assignment (AAG semantics, clean-room — from the pinned `e03fc556` source).**
Spec quest `rewards` are full reward objects, modelled by `internal/schema` with per-type
required/optional fields: item (`item` string or object form, `count`, `random_bonus`),
xp / xp_levels, table-backed (`loot` / `choice` / `all_table` → named spec tables),
command, advancement, toast, custom. `team_reward` and `auto`
(`disabled|enabled|invisible`) pass through on every type; unknown fields are errors
(§6.7).

- **Generated item rewards.** The generator proposes item rewards from the pack scan —
  the mod's own items are the pool: the headline item for chapter-finale / deep-DAG
  quests, utility and decorative items sprinkled per policy. Selection is deterministic
  in registry-name byte order; counts are policy-capped; reward items resolve against
  the pack scan exactly like task items.
- **XP fallback curve.** A quest that ends with no rewards gets one `xp` reward =
  `base + perChapter × chapterIndex` (+ `perDepth × depth` if the policy sets it,
  default 0) — AAG's fallback rule; quests with authored rewards are never augmented.
  Defaults (`base 50`, `perChapter 25`) are AAG's curve and §9's defaults.
- **Reward scale.** `--reward lean|standard|generous` (mult 0.5 / 1 / 2;
  `--reward-mult N` to override) scales `xp`/`xp_levels` amounts and item `count`s,
  floored at 1 — a build-time post-pass over the spec, so one reviewed spec re-emits at
  any generosity. Item `random_bonus` is never scaled.
- **Normalization.** Build combines a quest's multiple same-type xp rewards into one
  (first id kept, totals preserved — AAG's `_combine_quest_xp_rewards`), so §9's
  per-quest metrics stay readable.
- **Table interlock.** Authored spec `tables:` blocks and named refs resolve at build;
  an unresolvable name is a **hard error naming the ref** — we do not inherit AAG's
  warn-and-skip, which silently drops rewards. Table-backed reward types are never
  *generated*, only resolved from authored content; tables are reused from the target
  book at merge time (§6.13).
- **Still never generated:** `command` (arbitrary server commands) and `custom` (needs
  the R16 KubeJS handler). Humans may author them in a reviewed spec.

**Prose.** Titles and subtitles are templated from item display names. Description lines
are emitted as `TODO:<key>` placeholder tokens. `spec check` reports them as warnings and
the gates flag any `TODO:` token that reaches a book as templating residue (R9 — R20 is
taken by the silent-task-type rule, §1.7), so a placeholder can never slip through merge
unflagged.

**Density and shape.** `--density` caps quests per chapter; `--max-depth` caps
prerequisite chain length; the layout oracle (§5, `internal/layout`) places and checks the
generated tree, so generated output must lay out clean or the command fails.

**Not generated:** artwork, shops, themes, prose, campaign arcs. Reward *tables* and
table-backed rewards are authored content the spec may carry and build resolves
(§8 Reward assignment), never generated.

**M7 acceptance adds:** draft specs generate for 3 content mods of the real pack; each
passes `spec check` (prose warnings only) and builds into a book with zero hard
lint/layout findings; regeneration is byte-identical; a fixture jar with known recipes
produces a golden spec. Reward acceptance (§8): the golden spec shows the reward
assignment — item rewards with the xp fallback visible (a quest with authored rewards
stays untouched, one without gets the curve); reward items resolve against the pack scan
(`spec check` fails on a reward item the pack lacks); an unresolvable `table:` ref
errors with the ref named; one spec emitted at lean/standard/generous gives three
goldens differing only in scaled amounts, floored at 1; the generated book passes
`balance --policy` with zero flags under default settings.

## 9. Rewards balance (report-only)

Balance is a *distribution* property, not a verdict. The Python tool got this right: it
computes numbers offline and prints `FLAG` hints, and never fails a book. Go keeps that
contract and gets better inputs for free — a parsed book instead of regexes (the Python
script skips single-line `rewards: [{ ... }]` objects entirely).

`ftb-questgen balance <book> [--json] [--policy policy.json] [--strict]`

**Metrics** (pure function of the book, sorted output, no time):

| group | numbers |
|---|---|
| per quest | reward count by type, quests with no rewards, duplicate item rewards |
| XP | `xp` and `xp_levels` kept separate; per chapter total, per dependency depth, book median |
| items | reward item count distribution, stack-scale count (`>= 64`), total items per chapter |
| tables | entries, weight sum, `empty_weight`, `P(nothing) = empty/(empty+sum)`, `loot_size`, how many quests reference it |
| mix | share of xp / item / table / command rewards; command rewards listed explicitly (they run server commands) |

**Policy** (all optional, defaults match the generator's own curve):

```json
{ "xp":     { "base": 50, "perChapter": 25, "perDepth": 0, "tolerance": 2.0 },
  "items":  { "outlier": 6.0, "stackScale": 64 },
  "tables": { "maxEmptyChance": 0.5 },
  "scale":  1.0,
  "strict": false }
```

Flags: `xp outlier` (actual/expected outside `tolerance`, needs ≥ 4 XP rewards for a stable
median), `item outlier`, `stingy table`, `empty quest`, `command reward`, `duplicate reward`.
Expected XP per chapter is `base + perChapter × chapterIndex` (+ `perDepth × depth`) — the
generator's documented curve (§8) — so the report compares against intent, not against
whatever the book happens to do. The same policy file feeds `generate` (`--rewards`) and
`balance` (`--policy`): generation writes the curve, balance checks the result against it.
`scale` records the `--reward` level the book was built at (lean 0.5 / standard 1 /
generous 2), so cross-generosity comparisons state themselves; the curve defaults assume
`standard`.

**Exit codes**: `0` whenever a report was produced, flags or not. `--strict` turns flags into
exit `1` for CI use. Balance must never be part of the merge gate: taste does not block a
merge, and a book with odd numbers still loads.

**Not modelled**: item worth, fun, economy. There is no item-value table and inventing one
would dress opinion up as measurement; the report says "this quest pays 8× the median", and
a human decides if that is intended.

**Tests**: a fixture with one 8× XP reward (flags), one 64-item reward (flags), one table at
`P(nothing) = 0.75` (flags), one quest with no reward (counted, not flagged), and a clean
book that must report zero flags; plus a golden metrics JSON so drift is visible.

## 10. Testing strategy

- **Round-trip oracle (M1).** Real books are the spec for the writer: parse → re-emit →
  `bytes.Equal`. Goldens committed with `testdata/.gitattributes` `*.snbt -text`.
- **Schema conformance (M4/M6).** `internal/schema` is the single source of truth for task
  and reward types; a test asserts the registry covers every type named in
  `references/tasks-and-rewards.md` (the markdown is copied into `testdata/` with a pin
  comment so drift is a test failure, not a runtime surprise).
- **Platform matrix in CI.** `ubuntu-latest`, `windows-latest`, `macos-latest`, plus a
  cross-compile job. No test may require a shell, a network, or a game.
- **Live-check tier (optional, outside the Go matrix).** The canonical skill's
  `testbed_gate.py` boots a throwaway NeoForge server (FUQ testbed: portable JDK under
  `work/`, `--accept-eula` explicit) on a copy of the book and fails on invalid-item
  log lines or a quest count different from disk. No Go test requires it — CI stays
  offline — but the cutover keeps it as the live check for generated books: the one
  class `verify`'s two GETs cannot see (§1.7).
- **Golden books (M4+).** Spec → book, checked in, `go test -update` regenerates; ids are
  seeded so goldens are stable across platforms.
- **Geometry fixtures (M3).** Touching pair (pass), overlapping pair (fail), island (warn),
  decorative `0,0` stack (pass).
- **Negative fixtures (M2/M6).** One book per rule, including the real defects from the
  pack-b run: high-bit id, templating residue, dangling `table_id`, one-line group block,
  unnamed group, mistyped crate.
- **Portability fixtures.** CRLF, LF, mixed, a case-only filename difference, a path with
  spaces — asserted on the matrix.
- **Property tests.** SNBT parse/write idempotence; spec validation idempotence.
- **Generation determinism (M7).** Fixture jar with known recipes: golden spec, byte-identical
  regenerations across reruns and OSes; a crafted-cycle fixture must fail generation with a
  hard error naming the cycle; `TODO:` prose tokens flagged by `spec check` and R9
  (templating residue; R20 is the silent-task-type rule).
- **Reward fixtures (M4/M7).** Item object-form with `count`, `random_bonus`,
  `team_reward`, `auto: invisible`; unknown-field negative; xp-fallback fixture; scale
  goldens (same spec × lean/standard/generous, byte-diff limited to scaled amounts); an
  unresolvable `table:` ref errors naming the ref — AAG's warn-and-skip is deliberately
  not reproduced, and the fixture comment says why.
- **Reward-table fixtures (M1/M2/M5).** `reward_tables/` in the round-trip golden set;
  negative fixtures for a table id ≥ 2^63, a case-colliding `reward_tables/` filename,
  and a donor table whose id collides with the target's but whose content differs
  (merge hard-errors, never silently re-ids or overwrites).

## 11. Risks

| risk | mitigation |
|---|---|
| SNBT variants we have not seen | round-trip real books; preserve unknown fields; never normalise silently |
| Gate scope creep (R14–R20, KubeJS) | gates are separate packages with their own fixtures; each can ship alone |
| The format moves (MC 26.1 `main`) | pinned tags per target; adapters; `version` is read, not assumed |
| Windows path/line-ending surprises | `fsutil` owns every write; matrix CI from M0 |
| Layout quality is subjective | geometry gate is the contract; prose and icons are authored |
| Generated progression is wrong for a mod | the spec is reviewed before build; `balance` flags curve drift; `--density`/`--max-depth` shape the DAG; a bad generation is a spec fix, not a book fix |
| Spec authoring is the real cost | `generate` produces the draft spec (§8); ship a 20-quest example; `spec check` explains every failure; M9 can also ingest an AutoQuestGen draft |
| Merged quests reference tables with colliding ids or drifting content | id-preserving copy; content diff is a hard error; tables are never silently re-id'd or overwritten |
| Generated item rewards invent economy value the tool cannot know | scan-pool rewards are capped and scaled by policy; `balance` reports outliers; generosity is a visible build knob (`--reward`), not baked into the spec |

## 12. Cutover

**Status (M9 landed): steps 1 and 3 are done; step 2's retirement is the
remaining user step. The full record is
[../../docs/cutover.md](../../docs/cutover.md).**

1. ~~Run both toolchains on the same three mods in both styles; diff
   structurally~~ **DONE** — committed-fixture pipeline proof in
   `cmd/ftb-questgen/m9_test.go` (three mods × both styles, byte-identical
   reruns, all gates green, merge into committed target books); real-pack
   run on pack-b-oritech (oritech, farmersdelight, buildinggadgets2) with
   the structural diff in `docs/cutover.md` §2. Both toolchains converge on
   the qid scheme and the same group ids; draft selection diverges where
   documented (variant collapsing; `--density` trims prerequisites where
   the oracle's `--max-quests` keeps the tree shape — an open question, not
   a defect).
2. Keep `verify_load.py` for one release as a cross-check; Go `verify`
   replaces it last. Keep the testbed gate (`testbed_gate.py`) as the live
   check for generated books (§1.7, §10) — Go has no server tier, and
   `verify`'s two GETs do not replace it. **Kept; retire `verify_load.py`
   after one release of Go-primary use (the remaining user step).**
3. ~~Move `SKILL.md` to the binary; leave the Python tree marked legacy
   until M9 passes on a real pack~~ **DONE** — the replacement skill text
   is committed at `docs/cutover/SKILL.md` (apply it to the canonical
   skill in the `minecraft` repo — read-only from this repo, so the
   orchestrator applies it upstream); the in-repo `skill/SKILL.md`
   snapshot carries the legacy banner naming the Go binary as primary.

## 13. Deliberately not ported

Line-for-line ports of `skill/scripts/` internals (the pre-FUQ scripts' regex SNBT
parsing — the current skill parses through the vendored FUQ engine, and Go replaces that
whole dependency with `internal/snbt` — plus `pgrep` client detection, shell/venv
orchestration) — they are reference behavior under the §0 policy;
each has a named replacement in §4/§6.

GUI, prompt builders, scene editor, art browser, decor assets (102 MB), shop, campaign arc,
authored scenarios, transcript statistics. If a future spec needs one of these, it becomes a
new spec field, not a ported code path.

The ftb-universal-questbook toolchain as a product (module library, installer, wizards,
webui, server testbed): it solves a different problem — shipping a drop-in quest library.
The testbed boots a real server, which breaks the offline-tests boundary, so it is not
ported into the binary and never runs in the Go test matrix; the canonical skill adopted
it as its optional live-check tier (`testbed_gate.py`, §1.7/§10), and the rules worth
taking are folded into the gates with fixtures (§1.7), not ported as code.
