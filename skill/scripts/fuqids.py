#!/usr/bin/env python3
"""Computed ids for questgen content, on the FUQ qid scheme.

Ids are *computed* from where an object sits — `7B MM CC TT AAAA BBBB`, see
the vendored `tools/qid.py` — not minted randomly. Generated chapters claim
module numbers 0x70–0x7F (docs/plans/questgen-fuq-refactor-plan.md §P4), so
a generated id can never collide with a FUQ library module, another pack's
content, or a hand-minted random id, and every id serialises as a clean
positive long (the failure mode ftb_ids guards against).

Renumbering is conservative exactly like FUQ's import_chapter.py: an id that
is already correct for this module and slot is kept, so re-merging the same
donor or growing a chapter renumbers only what moved — and player progress,
which is keyed on quest ids, survives.

Scope here is a single chapter tree. Whole-book restamps (reward-table
files, data.snbt) stay with restamp_book.py for now (plan §P4).

usage (from merge_book.py):
    remap = fuqids.chapter_remap(data, fuqids.parse_module("0x70"))
    remap_tree(data, remap)
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import questenv  # noqa: E402

sys.path.insert(0, questenv.fuq_tools_dir())
import qid as _qid  # noqa: E402

HEX16 = re.compile(r"^[0-9A-Fa-f]{16}$")

#: Module numbers reserved for generated content. FUQ's library modules use
#: the low numbers (00–3F); anything questgen computes claims the high block
#: so the two id spaces can never meet. Recorded in
#: docs/plans/questgen-fuq-refactor-plan.md §P4.
RESERVED_BLOCK = range(0x70, 0x80)

#: Reward indexes start at 10 so a reward id is visually distinct from its
#: quest's task ids — same spacing FUQ's import_chapter.py uses.
REWARD_INDEX_BASE = 10

__all__ = [
    "RESERVED_BLOCK",
    "REWARD_INDEX_BASE",
    "chapter_remap",
    "group_id",
    "hexids",
    "is_loadable",
    "parse_module",
    "remap_tree",
]


def parse_module(text: str) -> int:
    """Module number from `0x70` / `70h` / `112` (0–255)."""
    value = int(text, 0)
    if not 0 <= value <= 0xFF:
        raise ValueError(f"module must be 0–255, got {value}")
    return value


def is_loadable(hex_id: str) -> bool:
    """True when the id parses as a positive signed long (first digit ≤ 7)."""
    return _qid.is_valid_id(hex_id) and _qid.to_long(hex_id) >= 0


def group_id(module: int, chapter_no: int = 1) -> str:
    """The chapter-group id for a generated chapter (module-wide slot)."""
    return _qid.qid(module, 0, "chapter_group", 0, chapter_no)


def qid_table(module: int, index: int) -> str:
    """The reward-table id for the module's k-th table (module-wide slot)."""
    return _qid.qid(module, 0, "reward_table", 0, index)


def hexids(value) -> list[str]:
    """Every string anywhere in the tree that looks like a 16-hex object id."""
    found: list[str] = []
    if isinstance(value, dict):
        for v in value.values():
            found.extend(hexids(v))
    elif isinstance(value, list):
        for v in value:
            found.extend(hexids(v))
    elif isinstance(value, str) and HEX16.match(value):
        found.append(value)
    return found


def remap_tree(value, remap: dict[str, str]) -> None:
    """Substitute every id string in the tree (in place)."""
    if isinstance(value, dict):
        for key, v in value.items():
            if isinstance(v, str) and v in remap:
                value[key] = remap[v]
            else:
                remap_tree(v, remap)
    elif isinstance(value, list):
        for i, v in enumerate(value):
            if isinstance(v, str) and v in remap:
                value[i] = remap[v]
            else:
                remap_tree(v, remap)


def _ident(node) -> str:
    value = node.get("id") if isinstance(node, dict) else None
    return value if isinstance(value, str) else ""


def _owned(value: str, module: int, chapter: int, kind: str) -> dict | None:
    """Parse `value` if it is already this library's id for this slot."""
    if not _qid.is_library_id(value):
        return None
    try:
        parts = _qid.parse(value)
    except ValueError:
        return None
    if parts["module"] != module or parts["chapter"] != chapter:
        return None
    if parts["type"] != kind:
        return None
    return parts


def chapter_remap(data: dict, module: int, chapter_no: int = 1) -> dict[str, str]:
    """Compute every id in one chapter tree from its position.

    Returns an old→new map to apply with ``merge_book.remap_tree`` (identity
    entries for ids that were already correct — applying those is a no-op).
    Raises SystemExit on a donor that uses one id in two different slots.
    """
    remap: dict[str, str] = {}
    taken: set[str] = set()

    def alloc(old: str, new: str, slot: str) -> None:
        if new in taken and old != new:
            sys.exit(
                f"error: computed id {new} ({slot}) is taken — module/chapter "
                "assignment collides with itself"
            )
        taken.add(new)
        if old == new:
            remap[old] = old  # already correct for this position
            return
        if old in remap and remap[old] != new:
            sys.exit(
                f"error: id {old} used in two slots ({remap[old]!r} then "
                f"{new!r} for {slot}) — donor is malformed"
            )
        remap[old] = new

    quests = [q for q in data.get("quests", []) if isinstance(q, dict)]

    chapter_old = _ident(data)
    if chapter_old and HEX16.match(chapter_old):
        alloc(chapter_old, _qid.qid(module, chapter_no, "chapter", 0, 1), "chapter")

    group_old = data.get("group")
    if isinstance(group_old, str) and HEX16.match(group_old):
        alloc(group_old, group_id(module, chapter_no), "chapter_group")

    # Owner numbers are an allocation order, not document order: a quest that
    # already carries its correct id keeps its number (FUQ import_chapter).
    owner_of: dict[int, int] = {}
    used: set[int] = set()
    for quest in quests:
        parts = _owned(_ident(quest), module, chapter_no, "quest")
        if parts and parts["owner"] and parts["owner"] not in used:
            owner_of[id(quest)] = parts["owner"]
            used.add(parts["owner"])
    nxt = 1
    for quest in quests:
        if id(quest) not in owner_of:
            while nxt in used:
                nxt += 1
            owner_of[id(quest)] = nxt
            used.add(nxt)

    for quest in quests:
        owner = owner_of[id(quest)]
        quest_old = _ident(quest)
        if quest_old:
            alloc(quest_old, _qid.qid(module, chapter_no, "quest", owner, 0), "quest")
        for kind, key, base in (
            ("task", "tasks", 0),
            ("reward", "rewards", REWARD_INDEX_BASE),
        ):
            children = quest.get(key) or []
            indexes: list[int] = []
            keep: dict[int, int] = {}
            child_used: set[int] = set()
            for position, child in enumerate(children):
                parts = _owned(_ident(child), module, chapter_no, kind)
                if (
                    parts
                    and parts["owner"] == owner
                    and parts["index"] not in child_used
                ):
                    keep[position] = parts["index"]
                    child_used.add(parts["index"])
            child_nxt = base + 1
            for position, child in enumerate(children):
                if position in keep:
                    index = keep[position]
                else:
                    while child_nxt in child_used:
                        child_nxt += 1
                    index = child_nxt
                    child_used.add(index)
                indexes.append(index)
            for child, index in zip(children, indexes):
                child_old = _ident(child)
                if child_old:
                    alloc(
                        child_old,
                        _qid.qid(module, chapter_no, kind, owner, index),
                        f"{kind} of quest {owner}",
                    )
    return remap
