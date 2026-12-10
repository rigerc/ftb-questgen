# QuestGen skill — fix plan from the pack-b three-questline run

Status: **plan, pending approval**
Source run: [Add Three Mod Questlines](t3-thread://v2/3f310567-abe5-49ad-b58d-f3f75d0de3cf/cffd3341-d6fc-45ea-8d9b-3b65897c20f5)
(`pack-b` 1.21.1 NeoForge, 24 chapters, Oritech + Refined Storage + Neo Tinkers' questlines)

Run state at last read (23:35): the sign-bit fix at thread [373] resolved it — all three chapters
load with stable ids, apply titles, stay in their groups, and the final render sweep is in
progress. Three full rebuilds were spent to reach one invariant that AutoQuestGen already
documents (§0.1).

## 0. Scope

The run asked for three mod questlines in an existing book. Generation and the in-game loop
both worked; the **merge stage is where the session burned ~2 hours and three full rebuilds**.
Every defect below is reproducible from the skill's current scripts, and none of them are
caught by the current gate (`snbt_lint.py`, 0 hard findings).

The plan therefore focuses on the one pipeline stage the skill documents but does not ship
(donor prep), the five bugs that silently corrupt ids and that `snbt_lint` cannot see (led by
the sign-bit id invariant in §0.1), and the SKILL.md claims that are factually wrong against
the bridge.

## 0.1 The actual root cause (found by the run at thread [373], after three rebuilds)

**FTB Quests stores object ids as *signed* 64-bit longs. Any 16-hex id whose first digit is
`8`–`F` is ≥ 2^63, throws in `Long.parseLong(s, 16)`, and is silently discarded and
**regenerated** by the loader.** A regenerated chapter loses its `group:`, a regenerated quest
loses its `lang` keys (blank titles), and saved progress detaches.

This is not folklore — it is documented in the vendored dependency the skill wraps,
[autoquestgen.py:361](/home/bond/.t3/projects/minecraft/vendor/AutoQuestGen/autoquestgen.py:361):

> `IMPORTANT: FTB Quests parses these with Long.parseLong(s, 16), which throws for anything
> >= 2^63. An id whose first hex digit is 8-F is silently thrown away on load and REGENERATED —
> which detaches chapters from their group and breaks any saved progress.`

Measured on disk:

| book | ids | high-bit (≥ 2^63) | first-nibble histogram |
|---|---|---|---|
| real `pack-b` book | 2559 | **0 (0.0%)** | 0–7 only, roughly uniform |
| AutoQuestGen output (`ftb_id`) | 1897 | **0 (0.0%)** | 0–7 only, roughly uniform |
| the hand-written `prep_donor.py` | 3 chapters × 31 quests | **~50%** | `random.choices("0123456789ABCDEF")` |

AutoQuestGen masks the sign bit (`val &= 0x7FFF…`) and ships a repair helper (`_safe_hexid`).
The skill's own scripts never mention the invariant, so the one script the run *had* to write —
re-iding for the merge — was the one script that could violate it, at a 50% per-object rate.

That single fact explains the whole saga:

- round 1: donor chapter `93DF3A1D114E8021` → `404 No chapter with ID` (misdiagnosed as a
  "load race", then as "`.pre-merge` inside the book");
- round 2: `97053B6582CA4221` and `8D42D68BBF7B1109` fail, `143AD406A3C93E7D` survives —
  exactly first-digit `9`/`8` vs `1`;
- the 13–15 re-id'd quests per chapter = the ~50% of uniformly-random ids that landed in 8–F.

Everything else in this document is real and worth fixing, but **this is the bug that cost the
session**, and it is a two-line fix plus one lint rule.

## 1. What the run actually hit

| # | Symptom | Real cause | Turns lost |
|---|---|---|---|
| 1 | NeoTinkers had **0 items / 0 goals** in the scan | `NeoTinkers-…-exp.2.jar` is a classloader shell; the mod lives in `META-INF/neotinkers-bridge/mod/*.jar` | ~6 |
| 2 | Resolver traceback on the Tinkers run | synthetic symlink mods dir went stale when pack-b updated `collective` 8.73 → 8.90 mid-session | 2 |
| 3 | `--scope goal` yields **1 quest** | goal was an early advancement; goal-scope routes only that advancement | 4 |
| 4 | `--density tiny` still gives **29–39 quests** | density is not a quest-count control | 3 |
| 5 | First render: `No chapter with ID 93DF3A1D114E8021` | first digit `9` → id ≥ 2^63 → loader dropped it (not a load race, not `.pre-merge`) | 3 (misdiagnosed twice) |
| 6 | Chapter + 13–15 quests **re-id'd by the game** | ~50% of the prep script's random ids had the sign bit set (§0.1); the `table_id` long corruption (§2 B1) was a smaller, separate defect | 8 |
| 7 | Quests rendered with **blank titles** | regenerated ids orphaned their `quest.<id>.title` lang keys | (same as 6) |
| 8 | `groups added: 0`, three orphan `chapter_group.*` titles | `merge_book.py` parses only multi-line `{ \n id: … }`; prep wrote `{ id: "…" }` | 3 |
| 9 | R2 hard finding in refined after two "fixes" | dep filter anchored `\n$` (dependency lines never end with a bare `\n` in that regex) | 3 |
| 10 | Loot-crate reward unfixable | `type: "choice"` `table_id` points into donor `data.snbt`, which merge never copies | 3 |
| 11 | User had to say **"game is still running"** | no guard on writing the book while a client holds it | 1 |
| 12 | Round 2, after the "clean" rebuild: **2 of 3 chapters missing or re-id'd again** | ids re-minted by the same unconstrained generator — sign bit, again (§0.1) | 6 |
| 13 | `GET /registry/chapter` → 400, `/quests/chapter/{id}` → 404 | no bridge routes documented; the agent guessed method names, then recovered the real routes by running `strings` over the bridge jar | 4 |
| 14 | Readiness looked healthy (`questsSynchronized: true`, `ready: true`) **while two chapters were absent** | readiness ≠ content; `GET /quests` was the only honest check | 2 |
| 15 | Chased `data.snbt` as a suspect | `data.snbt` holds no chapter ids (only settings, `version: 13`); the chapters carry their own ids | 2 |

## 2. Root causes

### A. Missing stage: donor prep (`prep_donor.py`)

`merge_book.py` merges *donor books*. The actual task is "take the one mod chapter out of a
6-chapter AutoQuestGen book and graft it into someone else's book". That requires re-id,
lang remap, decoration stripping, external-dep pruning and unmergeable-reward stripping —
all of which the agent hand-wrote in `/tmp/opencode/prep_donor.py`, in 4 revisions.

AutoQuestGen output shape (verified for this preset): `campaign_final_project`, `ch1`–`ch4`,
`shop_<hash>`, plus `lang/en_us.snbt`, `chapter_groups.snbt`, `reward_tables/`,
`resourcepacks/AutoQuestGen-Art.zip`. The mod chapter is `ch4` **for this preset**; the stable
identifier is the lang title, not the file name.

### B. Prep-script bugs that would ship silently

B0. **Sign-bit ids (§0.1) — the primary defect.** Any id-minting path must mask to 63 bits.
Fix: a single shared helper in the skill (`scripts/ftb_ids.py`) that mirrors AutoQuestGen:
`format(int(hashlib.sha256(seed).hexdigest()[:16], 16) & 0x7FFF_FFFF_FFFF_FFFF or 1, "016X")`,
plus `safe_hexid()` for donors/books that already contain high-bit ids, plus **lint rule R13**.
Never `random.choices("0123456789ABCDEF")`. Acceptance: `int(id,16) < 2**63` for every quoted id
in every file of a donor, a merged book, and a full generated book.

B1. **Unquoted 16-hex match.** `re.sub(r"[0-9A-F]{16}", …)` matched inside unquoted SNBT longs:

```snbt
table_id: 2492709722703021786L   # 16 hex digits inside the long
→ table_id: __R7__786L            # invalid Java long
```

FTB Quests' parser then rejects the object and reassigns ids at load. Fix: match only quoted
ids (`"([0-9A-F]{16})"`) and assert no `[0-9A-F]{16}[0-9A-Za-z_]` residue afterwards.

B2. **Placeholder prefix collision.** Sequential `__R{i}__` substitution replaces `__R1__`
inside `__R12__`. Fix: single `re.sub` with a callback, no placeholders:

```python
remap = {old: fresh() for old in re.findall(r'"([0-9A-F]{16})"', txt)}
txt = re.sub(r'"([0-9A-F]{16})"', lambda m: '"%s"' % remap[m.group(1)], txt)
```

B3. **External dependency edges.** The donor mod chapter depends on donor onboarding quests
(`151319FC99A91516`, `8E01B8286B379933`). Fix: drop dep ids not in the chapter's own quest set.

B4. **Orphan lang keys.** Dropping quests without dropping their `quest.<id>.*` keys leaves the
book with keys that match no object (and, inverted, blank titles when ids move). Fix: emit only
keys whose id is in the remapped own-quest set.

B5. **`type: "choice"` reward.** `table_id` is a uid into donor `data.snbt`. Merge never copies
`data.snbt` (by design), so the reward can never resolve. Fix: strip the whole reward object
(`type: "choice"`/`"loot"`), keep `xp`, `xp_levels`, `item`, `command` only if they don't
reference donor-local tables.

B6. **Hardcoded `ch4.snbt` + hardcoded chapter id `7C2B54A950662844`.** Both are preset-specific.
Fix: select by `--chapter` (file stem) or by `--title <regex>` resolved through the donor lang,
and resolve the chapter id from the file itself.

B7. **Broken dep regex.** `r"^(\t\t\tdependencies: \[)(.*)\]\n$"` never matched (the line
continues with more fields). Fix: `r"^(\t\t\tdependencies: \[)(.*?)\]"` with `re.M`, and drop
the empty-dep case by deleting the line rather than emitting `dependencies: []`.

### C. `merge_book.py`

C1. `GROUP_BLOCK = r"\n(\t*)\{\n(\t*)id:…"` only accepts multi-line groups → the one-line form
is silently skipped and the merge reports `groups added: 0` as **success**. Fix: accept both,
and hard-fail if a merged chapter's `group:` id is absent from the target `chapter_groups.snbt`
after the merge.

C2. Backup dir is `book / ".pre-merge"`, i.e. **inside** `quests/`. FTB Quests doesn't scan it,
so it was not the cause of the re-id (the corrupted ids were), but it made the agent believe it
was, and it puts stray `.snbt` inside a data directory with the same filenames as live chapters.
Fix: `<book>.pre-merge-<timestamp>/` as a sibling, and print the path.

C3. Lint gate lints the **whole target book after copying**, so 534 pre-existing pack-b warnings
drown the merge's own findings and nothing is validated *before* the write. Fix: lint the donor
first (refuse on hard), snapshot the target's finding count, then report a delta (`+0 hard,
+2 warn`) and the first N *new* findings only.

C4. Collision check compares the whole donor book, so an unselected donor chapter that happens
to collide blocks a legitimate `--only` merge. Compare selected chapters only.

C5. No running-client guard. Add a preflight: locate the instance from `<book>/../../..`, read
`config/ftbquests-bridge/runtime.json` and `~/.mcpfabric/bridges/*.json`, `pgrep -f` the
instance path. If live: refuse with "stop the client first — it re-saves the book on exit".

C6. No reward validation. Add: every `table_id:` / `reward_table:` in the chapters being copied
must resolve in the target `reward_tables/` or `data.snbt`; otherwise hard-fail with the file
and quest id (C2 + B5 would have caught the whole re-id episode).

### D. `snbt_lint.py` blind spots

Current rules R1–R7 all pass on a book that the game then rewrites. Add:

- **R8** every `table_id` / `reward_table` reference resolves (reward_tables or data.snbt).
- **R9** every object id *field* is quoted 16-hex, and no `[0-9A-F]{16}[0-9A-Za-z_]` residue
  anywhere (catches B1 directly).
- **R10** lang has no keys for ids that don't exist in the book (catches B4, and the orphan
  `chapter_group.*` keys from bug 8).
- **R11** every chapter `group:` id exists in `chapter_groups.snbt` (catches C1).
- **R12** no 3-tab `description:` in a 1.21 book (catches F1).
- **R13** every id is `< 2^63`, i.e. first hex digit `0`–`7` (catches §0.1 — the highest-value
  rule in this document, and the one the real book and AutoQuestGen already satisfy 100%).

R9–R13 are cheap, data-independent, and would have gated every one of the four rebuilds.
R13 in particular is ~5 lines of Python and would have turned a two-hour debugging session into
one lint failure.

### E. `SKILL.md` — wrong facts and missing workflow

E1. §3.1 "bridge HTTP `GET /` → `{ok:true}`" is wrong: `GET /` is **404**, correct is
`GET /health`.

E2. §2.5 tells the agent to drive the bridge with `POST /rpc` + `screen.get`. `screen.get` is
**mcpfabric**, not the quest bridge (port 25699 vs 25599). The quest bridge is REST and has no
`/rpc`. Undocumented read routes that work read-only:
`GET /health`, `GET /quests`, `GET /quests/chapter/{id}`, `GET /quests/object/{id}`,
`GET /quests/search?q=&type=`, `GET /reward-tables/{id}`, `GET /task-types`,
`GET /reward-types`, `GET /{task,reward}-types/{id}/schema`,
`GET /registry/{kind}`. Only `POST /client/render` is allowed read-only.

E3. The read-only gate rejects **any** non-GET before route matching, returning
`403 read_only "Quest mutations are disabled"`. A typo'd method name therefore looks like a
permissions problem — which is exactly what the agent concluded ("the map-read is gated") and
then abandoned map reads. Document the gate and that `readOnly` (default `true`) lives in
`config/ftbquests-bridge.json` (`BridgeConfig.readOnly`), while the per-launch token/port live
in `config/ftbquests-bridge/runtime.json`.

E4. No nested/shell-jar support and no "0 items scanned" preflight. Add a scan step that lists
jars yielding 0 items, detects `META-INF/*/mod/*.jar`, and materialises a flat scan dir.

E5. No goal→size guidance. Facts from this run: `--scope goal` + early advancement = 1 quest;
`--scope selected` over one mod's jar = the full mod (39 quests); `--density tiny` ≈ 29–39 for
a tech mod. State that density does not set quest count, and that trimming to N quests is a
post-generation edit step (or a `--max-quests` curation pass), not a density flag.

E6. `generate_book.sh` line 30 hardcodes `--preset epic --scope selected --shop` *and* appends
`"$@"`, so callers silently produce duplicate flags where last-wins. In this run `--scope goal`
overrode `selected` by accident. Make `--scope`, `--preset`, `--no-shop` first-class arguments
and echo the effective command.

E7. §0/§1 claim everything lives in `work/` from `bootstrap.sh`; this machine runs from
`vendor/AutoQuestGen` via `QUESTGEN_AAG` / `QUESTGEN_WORK`. Document the env vars as the
supported path and that a prebuilt vendor checkout is equivalent.

E8. No "client must be stopped" rule. §4 only says restart after edits. Add to §2/§3/§3b:
stop client → write book → launch → verify, and never render mid-merge.

E9. `render_chapters.mjs` reports a chapter id/title that can differ from the on-disk file
(the stale-book case), and `report.json`'s `clipped:false` disagreed with the visual. Add a
disk-vs-live chapter id comparison with an explicit "client is running an older book, restart"
error, plus per-chapter `warnings[]` instead of a single boolean.

E10. Minor: `list_goals.py`'s cache is the raw scan dict (top-level `mods`/`items`/`advancements`),
not `{"scan": …}` — the agent wasted a turn on `KeyError: 'scan'`. Write a small
`<cache>.summary.json` sidecar and document the shape.

E11. §3b never says what happens to artwork for merged chapters. This run stripped all
`autoquestgen:` decorations to match pack-b's Create theme; that contradicts §2.3 (enable the
art pack). State the rule: merged chapters drop donor images unless `--keep-art` and the art
pack is installed.

## 3. Fix plan

### P0 — prevents silent corruption (do first)

0. **Enforce the 63-bit id invariant (§0.1), before anything else.** Add
   `scripts/ftb_ids.py` (`new_id()`, `safe_hexid()`, `is_loadable(id)`), use it in
   `prep_donor.py` and any future id minting, and add **R13** to `snbt_lint.py`. Also run
   `safe_hexid` over donor books at prep time so an upstream that ever regresses cannot poison a
   merge. Acceptance: every quoted id in every file is `< 2**63`; a fixture with
   `93DF3A1D114E8021` fails with one clear finding; the three real donors lint clean and the
   game keeps every chapter/quest id across a relaunch (compare `GET /quests` before/after).
   Without this, every other fix in this list is untestable — the book loads and lies.
1. **Ship `scripts/prep_donor.py`** (B0–B7) with `--chapter-file|--title`, `--group`, `--title`,
   `--filename`, `--keep-art`, `--strip-choice-rewards` (default on), and a `--dry-run` that
   prints the id remap table. Acceptance: on the three real donors, `snbt_lint` R8–R13 clean,
   `grep -E '[0-9A-F]{16}[0-9A-Za-z_]'` empty, `table_id` count 0, one `chapter_group` title per
   donor, 31 quests each.
2. **Harden `merge_book.py`** (C1–C6). Acceptance: merging a donor whose group block is
   one-line adds the group; a donor with a dangling `table_id` is refused *before* the copy;
   running while the clone client is up is refused with the pid; backup created as a sibling;
   output shows `+N hard / +M warn` vs baseline.
3. **Add lint rules R8–R13** (D). Acceptance: the exact corrupted donors from this run
   (`C0E83206ABDD3D4A786L`, `table_id`, one-line groups, orphan lang keys, `93DF…`,
   inline `description:`) each fail with one hard finding per defect.
4. **Correct `SKILL.md`** E1–E3, E8 and the route table in L below (health route, REST route
   table, read-only gate, stop-client rule). These are one-line factual fixes that cost the run
   the most turns.
5. **Fix `snbt_upconvert.py` description drop** (F1 below) and gate it with a lint rule.
   Verified bug, one-character fix, duplicates text in every chapter it touches.
6. **Preserve line endings in `merge_book.py`** (F2 below) and fail `generate_book.sh` on hard
   lint findings (F3). Verified: the merge silently rewrote two of the host's files.
7. **Add `scripts/verify_load.py`** (L below): reconcile the on-disk book against
   `GET /quests` after boot, joined on chapter `filename`. This is the check that would have
   caught rounds 1, 2 and 3 in one step each, instead of 24-chapter render sweeps.

### P1 — removes the next class of stalls

5. **`scripts/scan_mods_dir.py`** (E4/E5): build a flat scan dir from a pack's `mods/`,
   extract nested jars, validate symlinks, print `jars scanned / 0-item jars / nested jars
   flattened`, and cache-key on the resolved file list + sizes so a mid-session pack update is
   detected instead of producing dangling links.
6. **Goal/size contract** (E5/E6): first-class `--scope/--preset/--shop` in
   `generate_book.sh`; `list_goals.py --estimate` that reports chapters/quests per goal before
   generation; SKILL.md table (goal scope vs selected, density ≠ count, curation step).
7. **`render_chapters.mjs` assertions** (E9): compare on-disk chapter ids to the live book,
   abort with a restart instruction on mismatch; `warnings[]` per chapter.

### P2 — documentation and regression protection

8. E7/E10/E11 doc corrections; instance clone via `prismmcp`/`trident` instead of `cp -a`
   (837 MB copy with no "is it running" guard).
9. **Fixture test** (new `scripts/tests/`): a checked-in miniature AutoQuestGen-shaped book
   (6 chapters, lang, groups, reward tables incl. one `table_id`) + a target book; assert
   prep → merge → lint end-to-end, plus unit tests for B1/B2 (id remap round-trip on quoted ids,
   unquoted longs untouched, `__R1__`/`__R12__` adjacency) and C1 (one-line vs multi-line group
   blocks). Run from a `run_tests.py` like AutoQuestGen's.

## 4. Where to edit

Canonical source is `.agnostic-ai/skills/questgen/`; the `.opencode`/`.claude`/`.agents`/`.pi`
copies are generated (`.opencode` carries the "do not edit" banner). Edit canonical, then
`agnostic-ai sync`. Generated copy of this plan: `docs/plans/questgen-mcp-plan.md` §M6 should
link here.

## 5. Non-goals

- Reworking AutoQuestGen itself (nested-jar support is a wrapper concern; upstream is MIT and
  pinned).
- Turning `--density` into a quest budget; curation is a separate deliberate step.
- Enabling bridge writes (`readOnly:false`) by default — it can execute command rewards.

## 6. Sequencing

P0 items 1–2 are one unit (prep and merge share the id/lang contract and the fixture). Item 3
depends on 1–2 only for the fixture. Item 4 is independent and can land immediately. P1.5 is
independent. Estimated shape: 4 implementation units, each with its own acceptance check, then
one end-to-end rerun of this exact three-questline task on `pack-b-questtest` to confirm the
session becomes linear (generate → prep → merge → launch → render → review, no rebuilds).

---

# Round 2 — further suggestions

Everything below is additional to §2/§3. F1–F3 are **verified against the artifacts of this
run** (files still on disk), not inferred.

## F. Verified defects in shipped scripts

**F1. `snbt_upconvert.py` fails to remove inline descriptions (off-by-`k`).**

`snbt_upconvert.py` promises "inline text → `lang/en_us.snbt`". The description branch does:

```python
body, nxt = collect_desc_body(block, k, "\t\t\t")   # nxt is block-relative, past the array
...
for kk in range(k, nxt - k):                        # should be range(k, nxt)
    drop.add(i + 1 + kk)
```

`nxt` already points past the array, so subtracting `k` again collapses the range. For the
common shape — a single-line description preceded by `dependencies:` (`k=1, nxt=2`) — the range
is **empty** and nothing is dropped.

Measured on this run's donors (`/tmp/opencode/qg-out/oritech/chapters/ch4.snbt`, post-pipeline):

| | count |
|---|---|
| quests with inline 3-tab `description: [` | 24 / 39 |
| quests with a `quest_desc` lang key | 25 / 39 |
| quests with inline 3-tab `title:` (should be 0) | 0 / 39 |

So 24 quests carry the **same** description twice: once inline, once in lang. Titles converted
correctly; only the description path is broken, and it breaks precisely for quests that have a
dependency line — i.e. most of them.

Consequence: whichever representation FTB Quests 1.21 prefers wins, the other is silently dead
weight, and the two can diverge (different escaping/line wrapping). The agent's own check at
thread [291] counted lang keys and inline blocks separately and read it as "1.21 style, good",
because nothing in the skill says inline text must be *absent*.

Fix: `range(k, nxt)`; add **R12** "no 3-tab `description:` in a 1.21 book" and a fixture test
asserting 0 inline descriptions after upconvert. This is a one-character fix with a measurable
quality effect on every generated book, not just merged ones.

**F2. `merge_book.py` silently rewrites the host book's line endings.**

pack-b's book is 100% CRLF (`file` on `data.snbt`, `chapter_groups.snbt`, `lang/en_us.snbt`,
`chapters/*.snbt`; `grep -c $'\r'` == line count). `merge_book.py` reads with
`read_text(encoding="utf-8")` (universal newlines → LF) and writes with `write_text`, so both
files it edits come back as LF:

| file in `pack-b-questtest` after merge | CRLF lines before | after |
|---|---|---|
| `lang/en_us.snbt` | 762 | **0** |
| `chapter_groups.snbt` | 6 | **0** |
| `chapters/welcome_chapter.snbt` (untouched) | 387 | 387 |

Meanwhile the copied donor chapters stay LF, so the book becomes a mix of LF and CRLF. FTB
Quests writes CRLF, so the next in-game save rewrites every line of the book again — full-file
churn for any pack tracked in git.

Fix: detect each target file's dominant ending and preserve it on write (read/write as bytes or
pass `newline=''`); normalise the incoming donor chapter to the host's ending; assert in a test
that a CRLF book stays CRLF except for the inserted lines.

**F3. `generate_book.sh:38` swallows the lint gate.**

```bash
"$PY" "$SCRIPT_DIR/snbt_lint.py" "$OUT" || true
```

The pipeline reports success with hard findings. SKILL.md's "must report 0 hard findings before
installation" is enforced only by a human reading the tail of the output — and in this run the
tail was `grep`-filtered twice. Fix: exit nonzero when hard findings exist, add
`--allow-findings`, and print the finding count in the final `OUT:` line.

## G. Merge semantics that still surprise

- **G1 `--all` is the default.** A bare `merge_book.py <book> <donor>` grafts the shop,
  exploration, nether and end chapters too. Require `--only`, or make `--all` need `--yes`.
- **G2 `order_index` is copied verbatim** from the donor (`2`, `4`) and can collide or mis-sort
  inside the host's groups.
- **G3 No style conformance.** Donor chapters keep `default_quest_shape: heptagon/pentagon/
  rsquare` and 1.55d nodes while the host renders `data.snbt` presets (`circle`, 1.0). The new
  questline will look foreign next to the Create chapters. Rewrite the host-owned fields
  (`order_index`, group order, default shape, hide-dependency-lines) from the host.
- **G4 Group dedupe is by id only** — a host group already titled "ORITECH" gets a second group
  with the same title.
- **G5 No `data.snbt` version comparison** between donor and host before merging.
- **G6 No `--dry-run`** — show chapters/groups/lang keys/findings without writing.
- **G7 `merge_lang` doesn't report skipped keys**, and appends donor lines verbatim, so a donor
  line ending in a comma would double it.

## H. Donor validity — the documented use case, unvalidated

- **H1 Cross-pack merges are allowed but never item-checked.** §3b exists so a donor from one
  pack (the aero-smps line) can land in another. Nothing re-validates task/reward items against
  the **host** pack's mods, so a lean-a donor can carry tasks whose item is unobtainable in
  pack-b — the worst failure mode for generated quests. Add `merge_book.py --validate-items
  <host_mods>` reusing `missing_item_resolver`'s jar index, and refuse (or strip) tasks whose
  item is absent.
- **H2 No provenance.** This run hit both halves of the problem: a stale prepped donor ("the
  prepped refined donor is stale") and a pack that changed underneath it (`collective` 8.73 →
  8.90). Write `donor.json` at prep time — host pack path, mods manifest (name/size/sha1), the
  AutoQuestGen scan-cache key (`scan_cache_<sha1>` already exists), AAG commit, goal, density,
  prep version. `merge_book` refuses on host-manifest mismatch unless `--allow-drift`; that is
  the machine-checkable version of "regenerate the donor".
- **H3 `list_goals.py` trusts its pickle blindly** — no hash/version sidecar, so a pack update
  yields a stale goal index with no warning.

## I. Review-loop economics

- **I1 Renders are oversized.** 2560×1440 / ~5.5 MB per chapter (24 chapters = ~132 MB) for a
  2× GUI scale. Downscale, crop to content bounds, and emit a contact sheet; keep one
  full-res render per flagged chapter.
- **I2 No numeric layout data.** Emit `layout.json` (node bboxes, overlapping pairs,
  out-of-viewport nodes, orphans, dependency length). The "icon clipped at the right edge"
  excursion cost 4 steps and still ended with a wrong answer (`clipped:false` while it visibly
  looked clipped) — a bbox list settles it in one read.
- **I3 Annotate renders** with quest id + title so findings are citable and map straight to
  SNBT lines instead of "that big node".
- **I4 `report.json` `clipped` is a boolean guess.** Return `contentBounds`, `viewport`,
  `outOfViewport[]` and define `clipped` as "content exceeds viewport".
- **I5 No findings artifact.** §3.4 asks for a report; this run produced none, and every render
  lived in `/tmp`. Require `findings.md` beside the renders.

## J. Workflow and hygiene

- **J1 No promotion step.** The run ended with a verified clone and never applied to pack-b.
  Add an explicit "install into the real pack" phase: backup name, before/after manifest,
  confirmation prompt, and the same stop-the-client rule.
- **J2 Scratch in `/tmp`.** Prep scripts, donors and renders are lost on reboot and invisible to
  review. Use `work/runs/<utc-ts>/` with `run.json` (argv, versions, hashes), `donors/`,
  `renders/`, `findings.md`; clean only on `--keep`.
- **J3 `cp -a` instance clone** (837 MB, copies logs/backups/crash-reports, no liveness check,
  then patched with `sed`). Prefer a launcher clone; if copying, `rsync` with excludes and
  assert the source is stopped.
- **J4 Iterate-twice rule.** If a helper script needs a third revision in one session, stop and
  ship it into the skill with a test. This run revised `prep_donor.py` four times and each
  revision introduced the next defect (B1 → B3 → B7 → C1).
- **J5 Ban observed-run constants.** `ch4.snbt` and chapter id `7C2B54A950662844` were baked in
  from one preset; select by title/schema instead.

## K. Skill structure

- **K1 Split SKILL.md.** It is simultaneously a workflow, a bridge API reference, a launcher
  guide and a safety policy. Move the HTTP route table to `references/bridge-http.md`, launcher
  specifics to `references/launchers.md`, and a `references/snbt-schema.md` that states which
  fields are host-owned (`filename`, `order_index`, `group`) vs donor-owned. That is the
  progressive-disclosure shape the other skills use, and it stops the next factual drift from
  bloating the main file.
- **K2 `scripts/selftest.py`** wired into `bootstrap.sh`: fixture book → upconvert → prep →
  merge → lint, asserting the R8–R13 outcomes. A broken skill then fails loudly instead of
  producing a book that loads and lies.
- **K3 Ship one golden prepared donor** in the docs so prep output is reviewable at a glance.

## L. Load verification — what the run actually needed

The bridge can answer "what does the game think the book is?" in one request. The run found that
only after guessing at `/rpc` and then recovering the routes by running `strings` over its own
bridge jar. Document it and script it.

**L1. `GET /quests` is the source of truth.** Shape:
`{chapterGroups: [{id, title, chapters: [{id, title, filename, …}]}], rewardTables: […]}`.
Chapters carry `filename`, so a verifier can join disk → live and report, per chapter:

| condition | detection | what it meant in this run |
|---|---|---|
| missing | filename on disk, no live chapter with it | refined (round 2) |
| re-id'd | same filename, different `id` | neotinkers (rounds 1 and 2) |
| blank title | live `title` is `""` | neotinkers (round 2) |
| group fallback | live group is the default `0000000000000000` | neotinkers (round 2) |
| stale | id matches but md5 changed since render | the pre-restart render |

`scripts/verify_load.py <instance> [<book>]` should assert all five, print a table, and exit
nonzero on any anomaly. It runs in seconds, costs one HTTP call, and replaces the
"render 24 chapters and squint" loop as the first post-boot gate.

**L2. `GET /client/state` is the readiness signal, not the correctness signal.** It returns
`{clientAvailable, worldLoaded, questsSynchronized, ready, captureBusy, screen, window{width,
height,guiWidth,guiHeight,guiScale,focused,minimized,visible}}`. In this run both
`questsSynchronized: true` and `ready: true` were true **while two of the three new chapters
were absent**. Never gate on readiness alone; gate on L1.

**L3. The real route table** (from `BridgeHandlers`; the skill documents none of it):
`GET /health`, `GET /quests`, `GET /quests/chapter/{id}`, `GET /quests/object/{id}`,
`GET /quests/search?q=&type=`, `GET /quests/dependencies`, `GET /reward-tables/{id}`,
`GET /task-types`, `GET /reward-types`, `GET /{task,reward}-types/{id}/schema`,
`GET /registry/{kind}`, `GET /client/state`, `POST /client/render`; mutations
(`POST /quests/object/{id}/move`, chapter/group edits) exist only when `readOnly:false`.

**L4. `/registry/{kind}` is for *game* registries** — `items, blocks, fluids, entity_types,
mob_effects, stats, biomes, structures, dimensions, advancements`. `/registry/chapter` and
`/registry/chapterGroups` are `400 unknown registry kind` by design; quest structure comes from
`/quests`.

**L5. `POST /rpc` does not exist on the quest bridge.** That JSON-RPC shape is mcpfabric, on the
other port (25699 vs 25599). Two servers, two APIs — say so in the skill.

**L6. `data.snbt` holds settings only** (`default_quest_shape`, `presets`, `progression_mode`,
`version: 13`, …) and no chapter or quest ids. Three turns were spent treating it as a suspect.

## Round-2 priority

| Priority | Items | Why |
|---|---|---|
| P0 (add) | F1, F2, F3, L1 | verified bugs, tiny fixes, affect every generated/merged book |
| P1 (add) | H1, H2, G1, I2, L2–L5 | wrong content or wrong merge, silent |
| P2 (add) | G2–G7, I1, I3–I5 | quality and review cost |
| P3 (add) | J1–J5, K1–K3 | durability of the process |

---

## Follow-up

P0 of this plan landed in `9d0306e`. The next step is not more rules — it is **less surface**:
see [questgen-slim-plan.md](questgen-slim-plan.md) for the cut list (screenshot rig out of the
core path, art/shop off by default, prep folded into merge, deterministic test tiers, and
`layout_check.py` as the offline geometry gate).
