#!/usr/bin/env python3
"""Offline SNBT linter for FTB Quests books.

Implements the first rules from the ftb-quests skill so a generated book is
checked before it ever touches a live client. Regex-based by design: it reads
the text FTB Quests actually writes and flags violations with file:line.

Rules implemented:
  R1  object ids are 16 uppercase hex chars [0-9A-F] (flags case/length errors)
  R2  dependencies reference known ids within the book
  R3  chapter.<id>.title and quest.<id>.title exist in lang/*.snbt   (WARN);
      a title that exists but is blank once &-codes are stripped — what
      the styled generator writes for a blank input — is hard
  R4  chapter `filename` field matches the file name
  R5  task/reward `type` values are unprefixed (no "ftbquests:"/"minecraft:")
  R6  dependency graph is acyclic
  R7  no comma-separated same-level fields (SNBT uses newline separation)
  R8  reward `table_id` / `reward_table` references resolve in reward_tables/
  R9  no id-templating residue (`__R1__`) and no malformed `table_id` literal
  R10 lang keys reference objects that exist in the book                (WARN)
  R11 every chapter `group:` id exists in chapter_groups.snbt
  R13 every id is < 2^63, i.e. first hex digit 0-7. FTB Quests parses ids
      with Long.parseLong(s, 16); a high-bit id is silently REGENERATED on
      load, dropping the chapter's group and orphaning its lang keys.
  R14 task/reward `type` values are known and carry their required fields
      (a `kill` task without `entity:`, a `command` reward without
      `command:`). Unknown types are WARN: mods can register their own.
  R15 data.snbt top-level fields are well-formed: booleans are true/false,
      numeric fields parse, progression_mode is a known enum, and keys are
      known (a typo'd key silently falls back to its default at load).
  R16 `type: "custom"` rewards ↔ KubeJS. Every custom reward wants an
      FTBQuestsEvents.customReward() handler in kubejs/server_scripts —
      NOT FTBQuestsKubeJSEvents (that event does not exist) — and every
      handler id should exist in the book.                     (WARN)
  R17 lang color codes are valid (&0-&f, &k-&o, &r); an invalid code
      renders literally in the player's tooltip.               (WARN)
  R18 every group in chapter_groups.snbt has a chapter_group.<id>.title
      lang key — without it the group header renders blank in the
      sidebar (R11 only checks that the id exists).
  R19 a crate-named reward table (crate/loot in the file name) without
      a rarity preset word (common/uncommon/rare/epic/legendary) gets
      no auto loot-crate styling.                              (WARN)
  R20 task types that fail silently (ported from FUQ validate.py, which
      verified them against a live server): `stage` is HARD — FTB accepts
      it, silently rewrites it to `type: "custom"`, and the quest becomes
      uncompletable (the book loads, the quest count is right, nothing
      errors); `location` is WARN — it works but pins the quest to fixed
      coordinates in one world.                                (WARN/HARD)

(R12 — inline description duplicated in lang — was dropped: the upconverter
moves inline text to lang, so the duplicate no longer occurs in new books.)

`--strict` promotes WARN rules (R3-missing, R10, R14-unknown, R15-unknown-key,
R16, R17, R19, R20-location) to hard findings.

The task/reward type table and field requirements come from the vendored
ftb-quests reference: references/tasks-and-rewards.md (same rules doc,
data.snbt schema from its SKILL.md).

Object-id detection: an `id:` line whose following lines (before the next
`id:`) contain a `type:` sibling is a task/reward object; namespaced values
("create:andesite") are item/entity ids, never object ids.

Usage:  python snbt_lint.py <quests_dir>   # dir with data.snbt, chapters/, lang/
Exit 0 = clean, 1 = findings.
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import ftb_ids  # noqa: E402

ID_LINE = re.compile(r'^(\s*)id:\s*"([^"]+)"', re.M)
DEPS_FIELD = re.compile(r"^\s*dependencies:\s*\[([^\]]*)\]", re.M | re.S)
DEP_ITEM = re.compile(r'"([^"]+)"')
FILENAME_FIELD = re.compile(r'^\s*filename:\s*"([^"]+)"', re.M)
TYPE_FIELD = re.compile(r'^\s*type:\s*"([^"]+)"', re.M)
LANG_KEY = re.compile(r'^\s*([A-Za-z0-9_.]+)\s*:\s*"', re.M)
COMMA_LINES = re.compile(r"^\s*[^{}\[\]]*,\s*$", re.M)
GROUP_REF = re.compile(r'^\s*group:\s*"([0-9A-F]{16})"', re.M)
GROUP_IDS = re.compile(r'id:\s*"([0-9A-F]{16})"')
TABLE_ID = re.compile(r"^\s*table_id:\s*([^\s}]+)", re.M)
REWARD_TABLE_REF = re.compile(r'^\s*reward_table:\s*"([^"]+)"', re.M)
RESIDUE = re.compile(r"__R\d+__")
LANG_ID_KEY = re.compile(
    r"^\s*(chapter|quest|chapter_group)\.([0-9A-Fa-f]{16})\.", re.M
)

# task/reward types and their required sibling fields — from the vendored
# ftb-quests reference (references/tasks-and-rewards.md). R14.
KNOWN_TYPES = {
    "item",
    "checkmark",
    "kill",
    "location",
    "advancement",
    "dimension",
    "stat",
    "biome",
    "structure",
    "stage",
    "fluid",
    "energy",
    "xp",
    "xp_levels",
    "command",
    "choice",
    "all_table",
    "random",
    "loot",
    "toast",
    "custom",
}
REQUIRED_FIELDS = {
    "item": ("item",),
    "kill": ("entity",),
    "advancement": ("advancement",),
    "dimension": ("dimension",),
    "stat": ("stat",),
    "biome": ("biome",),
    "structure": ("structure",),
    "stage": ("stage",),
    "fluid": ("fluid",),
    "energy": ("value",),
    "xp": ("xp",),
    "xp_levels": ("xp_levels",),
    "command": ("command",),
}
REQUIRED_ANY = {"location": ("dimension", "position")}

# data.snbt top-level schema — from the ftb-quests skill. R15.
DATA_BOOLEAN_FIELDS = {
    "default_consume_items",
    "default_quest_disable_jei",
    "default_reward_team",
    "disable_gui",
    "drop_book_on_death",
    "drop_loot_crates",
    "hide_excluded_quests",
    "pause_game",
    "show_lock_icons",
}
DATA_NUMBER_FIELDS = {"detection_delay", "emergency_items_cooldown", "grid_scale"}
DATA_ENUMS = {"progression_mode": {"linear", "flexible"}}
DATA_KEYS = (
    DATA_BOOLEAN_FIELDS
    | DATA_NUMBER_FIELDS
    | set(DATA_ENUMS)
    | {
        "version",
        "default_autoclaim_rewards",
        "default_quest_shape",
        "lock_message",
        "loot_crate_no_drop",
    }
)
DATA_FIELD = re.compile(r"^\t([A-Za-z0-9_]+):[ \t]*(.*)$", re.M)

COLOR_CODE = re.compile(r"&([0-9A-Za-z])")
VALID_CODES = set("0123456789abcdefklmnor")
CUSTOM_REWARD = re.compile(r'^\s*type:\s*"custom"\s*$')
CUSTOM_REWARD_HANDLER = re.compile(
    r"[Cc]ustom[Rr]eward\s*\(\s*[\"']([0-9A-Fa-f]{16})[\"']"
)
KUBEJS_WRONG_EVENT = re.compile(r"FTBQuestsKubeJSEvents\.customReward")
TITLE_VALUE = re.compile(
    r'^\t(chapter_group|chapter|quest)\.([0-9A-Fa-f]{16})\.title:\s*"(.*)"\s*$',
    re.M,
)
STRIP_CODES = re.compile(r"&[0-9a-fk-orA-FK-OR]")
CRATE_HINT = re.compile(r"crate|loot", re.I)
RARITY_WORDS = ("common", "uncommon", "rare", "epic", "legendary")

# --- R20: task types that fail silently (ported from FUQ validate.py) ------
# `stage` was verified against a real server: FTB Quests accepts it, silently
# rewrites it to `type: "custom"`, and the quest can never be completed.
STAGE_LIKE_TYPES = {"stage": "hard", "location": "warn"}

HEXISH = re.compile(r"^[0-9A-Fa-f]+$")


def table_long(hex_id: str) -> int:
    """The signed 64-bit value FTB Quests stores for a reward table id."""
    value = int(hex_id, 16)
    return value - 2**64 if value >= 2**63 else value


def looks_like_object_id(value: str) -> bool:
    """A value that is *trying* to be an object id (not a namespaced item id)."""
    if ":" in value or " " in value:
        return False
    if re.fullmatch(r"[0-9A-F]{16}", value):
        return True
    # case/length errors on hex-like strings
    return len(value) != 16 or HEXISH.fullmatch(value) is not None


def valid_id(value: str) -> bool:
    return bool(re.fullmatch(r"[0-9A-F]{16}", value))


def collect_ids(text: str, path_name: str, findings: list) -> tuple[set[str], set[str]]:
    """Return (object_ids, task_or_reward_ids) for one chapter's text."""
    lines = text.splitlines()
    object_ids, tasklike = set(), set()
    for i, line in enumerate(lines):
        m = ID_LINE.match(line)
        if not m or not looks_like_object_id(m.group(2)):
            continue
        value = m.group(2)
        indent = m.group(1)
        # decorative image entries carry a sibling `image:` field at the same
        # indent; their ids are not quests
        near = lines[max(0, i - 7) : i + 8]
        if any(re.match(rf"^{re.escape(indent)}image:\s*", l) for l in near):
            continue
        # peek: does a `type:` sibling appear before the next id line / object end?
        lookahead = lines[i + 1 : i + 8]
        next_id = next(
            (
                j
                for j, l in enumerate(lookahead, i + 1)
                if ID_LINE.match(l) and looks_like_object_id(ID_LINE.match(l).group(2))
            ),
            None,
        )
        window = lookahead[: next_id - i - 1] if next_id is not None else lookahead
        if any(re.match(r"^\s*type:\s*\"", l) for l in window):
            tasklike.add(value)
            if not valid_id(value):
                findings.append(f"{path_name}: invalid task/reward id {value!r} (R1)")
            continue
        object_ids.add(value)
        if not valid_id(value):
            findings.append(f"{path_name}: invalid object id {value!r} (R1)")
    return object_ids, tasklike


def object_span(lines: list[str], idx: int) -> tuple[int, int]:
    """(start, end) line slice of the SNBT object containing lines[idx].

    The object's fields share the indent of lines[idx]; it starts after the
    first line above with a smaller indent and ends at the first line below
    with a smaller indent (the closing brace of the parent array).
    """
    indent = len(lines[idx]) - len(lines[idx].lstrip())
    start = 0
    for j in range(idx - 1, -1, -1):
        line = lines[j]
        if line.strip() and len(line) - len(line.lstrip()) < indent:
            start = j + 1
            break
    end = len(lines)
    for j in range(idx + 1, len(lines)):
        line = lines[j]
        if line.strip() and len(line) - len(line.lstrip()) < indent:
            end = j
            break
    return start, end


def type_objects(text: str) -> list[tuple[str, str, int]]:
    """(type, object text, 1-based line) for every task/reward object."""
    lines = text.splitlines()
    out = []
    for i, line in enumerate(lines):
        m = TYPE_FIELD.match(line)
        if not m:
            continue
        start, end = object_span(lines, i)
        out.append((m.group(1), "\n".join(lines[start:end]), i + 1))
    return out


def lint(quests_dir: Path) -> list[str]:
    findings: list[str] = []
    chapters_dir = quests_dir / "chapters"
    lang_dir = quests_dir / "lang"

    chapter_files = sorted(chapters_dir.glob("*.snbt")) if chapters_dir.is_dir() else []
    if not chapter_files:
        return [f"no chapter files under {chapters_dir}"]

    lang_text = ""
    for f in sorted(lang_dir.glob("*.snbt")):
        lang_text += f.read_text(encoding="utf-8", errors="replace") + "\n"
    lang_keys = set(LANG_KEY.findall(lang_text))

    ids: dict[str, str] = {}  # id -> chapter file
    edges: list[tuple[str, str, str]] = []  # (chapter, dep_id, path)
    quest_ids: set[str] = set()
    chapter_ids: set[str] = set()
    texts: dict[str, str] = {}

    for path in chapter_files:
        text = path.read_text(encoding="utf-8", errors="replace")
        texts[path.name] = text
        stem = path.stem

        m = FILENAME_FIELD.search(text)
        if not m:
            findings.append(f"{path.name}: missing required `filename` field (R4)")
        elif m.group(1) != stem:
            findings.append(f"{path.name}: filename {m.group(1)!r} != {stem!r} (R4)")

        # a chapter's own id is the first object id in the file; lang keys use it
        chapter_id = next(
            (
                m.group(2)
                for m in ID_LINE.finditer(text)
                if looks_like_object_id(m.group(2))
            ),
            None,
        )
        if chapter_id:
            chapter_ids.add(chapter_id)
            if not valid_id(chapter_id):
                findings.append(
                    f"{path.name}: chapter id {chapter_id!r} is not 16 uppercase hex (R4)"
                )
        else:
            findings.append(f"{path.name}: could not determine chapter object id (R4)")

        obj_ids, task_ids = collect_ids(text, path.name, findings)
        ids.update({v: path.name for v in obj_ids})
        quest_ids |= obj_ids - task_ids

        for dm in DEPS_FIELD.finditer(text):
            for dep in DEP_ITEM.findall(dm.group(1)):
                if not valid_id(dep):
                    findings.append(f"{path.name}: invalid dependency id {dep!r} (R1)")
                edges.append((stem, dep, path.name))

    for _src, dep, fname in edges:
        if dep not in ids and dep not in chapter_ids:
            findings.append(f"{fname}: dependency {dep} target not found in book (R2)")

    for cid in chapter_ids:
        if f"chapter.{cid}.title" not in lang_keys:
            findings.append(
                f"WARN chapters/{cid}.snbt: missing lang key chapter.{cid}.title (R3)"
            )
    for qid in quest_ids - chapter_ids:
        if f"quest.{qid}.title" not in lang_keys:
            findings.append(f"WARN lang: missing quest.{qid}.title (R3)")
    # value check: a title that is empty — or only &-codes, which the styled
    # generator writes for a blank input — renders blank in the book
    for m in TITLE_VALUE.finditer(lang_text):
        kind, value = m.group(1), m.group(3)
        plain = STRIP_CODES.sub("", value).strip()
        if not plain:
            findings.append(
                f"lang: {kind}.{m.group(2)}.title is blank once color codes "
                f"are stripped ({value!r}) (R3)"
            )

    for path in chapter_files + [quests_dir / "data.snbt"]:
        if not path.exists():
            continue
        for tm in TYPE_FIELD.finditer(
            path.read_text(encoding="utf-8", errors="replace")
        ):
            t = tm.group(1)
            if ":" in t:
                findings.append(f"{path.name}: namespaced task/reward type {t!r} (R5)")

    known = set(ids) | chapter_ids
    graph: dict[str, set[str]] = {}
    for _src, dep, _path in edges:
        if dep in known:
            graph.setdefault(dep, set()).add(dep + "")
            graph.setdefault(dep, set()).add(dep)
    # build reverse map properly: dep must exist before dependent chapter
    graph = {}
    for chapter, dep, _path in edges:
        if dep in known:
            graph.setdefault(dep, set()).add(chapter)
    state: dict[str, int] = {}
    stack: list[str] = []

    def dfs(node: str) -> None:
        state[node] = 1
        stack.append(node)
        for nxt in sorted(graph.get(node, ())):
            s = state.get(nxt, 0)
            if s == 1:
                cycle = " -> ".join(stack[stack.index(nxt) :] + [nxt])
                findings.append(f"dependency cycle: {cycle} (R6)")
            elif s == 0:
                dfs(nxt)
        stack.pop()
        state[node] = 2

    for node in sorted(graph):
        if state.get(node, 0) == 0:
            dfs(node)

    for path in chapter_files:
        text = path.read_text(encoding="utf-8", errors="replace")
        for lm in COMMA_LINES.finditer(text):
            line_no = text[: lm.start()].count("\n") + 1
            findings.append(
                f"{path.name}:{line_no}: trailing comma on a field line (R7)"
            )

    # --- R8: reward table references resolve ------------------------------
    tables: dict[int, str] = {}
    for tf in sorted((quests_dir / "reward_tables").glob("*.snbt")):
        tm = re.search(
            r'^\s*id:\s*"([0-9A-F]{16})"',
            tf.read_text(encoding="utf-8", errors="replace"),
            re.M,
        )
        if tm:
            tables[table_long(tm.group(1))] = tf.stem
    table_names = set(tables.values())
    for name, text in texts.items():
        for m in TABLE_ID.finditer(text):
            raw = m.group(1)
            if not re.fullmatch(r"\d+L", raw):
                findings.append(
                    f"{name}: malformed table_id {raw!r} — must be a decimal long (R8)"
                )
                continue
            value = int(raw[:-1])
            if value not in tables:
                findings.append(
                    f"{name}: table_id {value} has no matching reward_tables/ entry (R8)"
                )
        for m in REWARD_TABLE_REF.finditer(text):
            ref = m.group(1)
            if ref not in table_names and ref not in tables:
                findings.append(
                    f"{name}: reward_table {ref!r} has no matching reward_tables/ entry (R8)"
                )

    # --- R9: templating residue and malformed literals --------------------
    for name, text in list(texts.items()) + [("lang/en_us.snbt", lang_text)]:
        for m in RESIDUE.finditer(text):
            line_no = text[: m.start()].count("\n") + 1
            findings.append(
                f"{name}:{line_no}: id-templating residue {m.group(0)} (R9)"
            )

    # --- R10: lang keys that point at nothing -----------------------------
    known = set(ids) | chapter_ids
    groups: set[str] = set()
    groups_path = quests_dir / "chapter_groups.snbt"
    if groups_path.exists():
        groups.update(
            GROUP_IDS.findall(groups_path.read_text(encoding="utf-8", errors="replace"))
        )
    known |= groups
    for kind, value in LANG_ID_KEY.findall(lang_text):
        if value not in known:
            findings.append(
                f"WARN lang: {kind}.{value} matches no object in the book (R10)"
            )

    # --- R11: chapter groups exist ----------------------------------------
    for name, text in texts.items():
        m = GROUP_REF.search(text)
        if not m:
            findings.append(f"WARN {name}: no `group:` field (default group) (R11)")
        elif m.group(1) != "0000000000000000" and m.group(1) not in groups:
            findings.append(
                f"{name}: group {m.group(1)} is not in chapter_groups.snbt (R11)"
            )

    # --- R13: ids must parse as signed 64-bit longs -----------------------
    for name, text in list(texts.items()) + [("lang/en_us.snbt", lang_text)]:
        for value in ftb_ids.find_unloadable(text):
            line_no = text[: text.index(value)].count("\n") + 1
            findings.append(
                f"{name}:{line_no}: id {value} is >= 2^63 — FTB Quests will "
                "discard and regenerate it on load (R13)"
            )

    # --- R14: known types and their required fields -----------------------
    for name, text in texts.items():
        for t, span, line_no in type_objects(text):
            if t not in KNOWN_TYPES:
                findings.append(
                    f"WARN {name}:{line_no}: unknown task/reward type {t!r} "
                    "— mods may register their own (R14)"
                )
            missing = [
                f
                for f in REQUIRED_FIELDS.get(t, ())
                if not re.search(rf"^\s*{re.escape(f)}\s*:", span, re.M)
            ]
            any_of = REQUIRED_ANY.get(t)
            if any_of and not any(
                re.search(rf"^\s*{re.escape(f)}\s*:", span, re.M) for f in any_of
            ):
                missing = list(any_of)
            if missing:
                findings.append(
                    f"{name}:{line_no}: task/reward type {t!r} is missing "
                    f"required field(s): {', '.join(missing)} (R14)"
                )

    # --- R15: data.snbt is well-formed ------------------------------------
    data_path = quests_dir / "data.snbt"
    if data_path.exists():
        dtext = data_path.read_text(encoding="utf-8", errors="replace")
        for m in DATA_FIELD.finditer(dtext):
            key, value = m.group(1), m.group(2).strip()
            line_no = dtext[: m.start()].count("\n") + 1
            if key in DATA_BOOLEAN_FIELDS and value not in ("true", "false"):
                findings.append(
                    f"data.snbt:{line_no}: {key} must be true/false, "
                    f"got {value!r} (R15)"
                )
            elif key in DATA_NUMBER_FIELDS and not re.fullmatch(
                r"-?\d+(?:\.\d+)?[dLf]?", value
            ):
                findings.append(
                    f"data.snbt:{line_no}: {key} must be numeric, got {value!r} (R15)"
                )
            elif key in DATA_ENUMS and value.strip('"') not in DATA_ENUMS[key]:
                findings.append(
                    f"data.snbt:{line_no}: {key} {value!r} is not one of "
                    f"{sorted(DATA_ENUMS[key])} (R15)"
                )
            elif key not in DATA_KEYS:
                findings.append(
                    f"WARN data.snbt:{line_no}: unknown key {key!r} — a typo "
                    "silently uses the default at load (R15)"
                )

    # --- R16: custom rewards ↔ KubeJS customReward handlers ---------------
    custom_by_chapter: dict[str, set[str]] = {}
    for name, text in texts.items():
        lines = text.splitlines()
        for i, line in enumerate(lines):
            if not CUSTOM_REWARD.match(line):
                continue
            start, _end = object_span(lines, i)
            im = next(
                (
                    re.search(r'id:\s*"([^"]+)"', lines[j])
                    for j in range(start, i)
                    if re.search(r'id:\s*"', lines[j])
                ),
                None,
            )
            if im:
                custom_by_chapter.setdefault(name, set()).add(im.group(1))
    scripts_dir = None
    # kubejs sits at the instance root: <mc>/config/ftbquests/quests ->
    # <mc>/kubejs/server_scripts. Walk up a few levels, then try the book
    # dir itself (standalone/flat books in tests).
    for base in list(quests_dir.parents[:3]) + [quests_dir]:
        cand = base / "kubejs" / "server_scripts"
        if cand.is_dir():
            scripts_dir = cand
            break
    bound: dict[str, str] = {}
    if scripts_dir is not None:
        for f in sorted(scripts_dir.rglob("*.js")):
            stext = f.read_text(encoding="utf-8", errors="replace")
            for hm in CUSTOM_REWARD_HANDLER.finditer(stext):
                bound.setdefault(hm.group(1).upper(), f.name)
            if KUBEJS_WRONG_EVENT.search(stext):
                findings.append(
                    f"WARN {f.name}: FTBQuestsKubeJSEvents.customReward does "
                    "not exist — the event is FTBQuestsEvents.customReward "
                    "(R16)"
                )
    for name, cids in custom_by_chapter.items():
        for cid in sorted(cids):
            if scripts_dir is None:
                findings.append(
                    f"WARN {name}: custom reward {cid} cannot fire — no "
                    "kubejs/server_scripts found next to the book (R16)"
                )
            elif cid not in bound:
                findings.append(
                    f"WARN {name}: custom reward {cid} has no "
                    "FTBQuestsEvents.customReward() handler in "
                    "kubejs/server_scripts (R16)"
                )
    known = set(ids) | chapter_ids
    for cid, fname in sorted(bound.items()):
        if cid not in known:
            findings.append(
                f"WARN {fname}: customReward handler targets {cid}, which is "
                "not in the book (R16)"
            )

    # --- R17: valid color codes in lang ------------------------------------
    for m in COLOR_CODE.finditer(lang_text):
        if m.group(1).lower() not in VALID_CODES:
            line_no = lang_text[: m.start()].count("\n") + 1
            findings.append(
                "WARN lang/*.snbt:"
                f"{line_no}: invalid color code &{m.group(1)} — renders "
                "literally in the tooltip (R17)"
            )

    # --- R18: every chapter group has a lang title -------------------------
    # R11 checks the group id exists; FTB also needs chapter_group.<id>.title
    # or the group header renders blank in the sidebar.
    for gid in sorted(groups):
        if gid == "0000000000000000":
            continue  # FTB's default group, never titled
        if f"chapter_group.{gid}.title" not in lang_keys:
            findings.append(
                f"chapter_groups.snbt: group {gid} has no "
                f"chapter_group.{gid}.title in lang — the group header "
                "renders blank (R18)"
            )

    # --- R19: crate-named reward tables want a rarity preset ---------------
    # FTB auto-configures a crate's rarity styling when the table name
    # matches common/uncommon/rare/epic/legendary (vendored ftb-quests
    # reference); a crate-named table without one gets default styling.
    for tf in sorted((quests_dir / "reward_tables").glob("*.snbt")):
        if CRATE_HINT.search(tf.stem) and not any(
            w in tf.stem.lower() for w in RARITY_WORDS
        ):
            findings.append(
                f"WARN reward_tables/{tf.name}: crate-named table without a "
                "rarity preset word (common/uncommon/rare/epic/legendary) — "
                "no auto loot-crate styling (R19)"
            )

    # --- R20: task types that fail silently (ported from FUQ) --------------
    for name, text in texts.items():
        for t, _span, line_no in type_objects(text):
            if t not in STAGE_LIKE_TYPES:
                continue
            if STAGE_LIKE_TYPES[t] == "hard":
                findings.append(
                    f"{name}:{line_no}: task type {t!r} — FTB silently "
                    f'rewrites it to "custom" and the quest can never be '
                    "completed (R20)"
                )
            else:
                findings.append(
                    f"WARN {name}:{line_no}: task type {t!r} pins the quest "
                    "to fixed coordinates in one world (R20)"
                )

    return findings


def main(argv: list[str]) -> int:
    args = [a for a in argv[1:] if not a.startswith("--")]
    strict = "--strict" in argv[1:]
    if len(args) != 1:
        print(__doc__)
        return 2
    findings = lint(Path(args[0]))
    hard = [f for f in findings if strict or not f.startswith("WARN ")]
    for f in findings:
        print(f"FIND: {f}")
    print(
        f"{len(hard)} hard finding(s), "
        f"{len(findings) - len(hard)} warning(s)" + ("  [strict]" if strict else "")
    )
    return 1 if hard else 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
