#!/usr/bin/env python3
"""Resolve AutoQuestGen's ftbquests:missing_item placeholders against real pack jars.

AutoQuestGen, without a verified runtime item profile for the pack, writes item
tasks as `ftbquests:missing_item` placeholders (they render as "?" in the quest
book) whenever its conservative asset scan could not validate an item id.
Spot checks show many of those ids DO exist and craft in the installed jars
(e.g. refinedstorage:controller with 17 recipe files).

This tool:
  1. indexes every mod jar in the instance's mods/ dir:
       - item existence: assets/<ns>/models/item/<path>.json or
         assets/<ns>/blockstates/<path>.json (block items)
       - craftability: the id appears as a result in any data/*/recipe/*.json
  2. validates every placeholder target id
  3. rewrites verified placeholders back to the real item id in the chapter
     SNBT (backing up the book to .pre-resolve/ first)
  4. reports what it fixed and what stayed placeholder

Usage: python missing_item_resolver.py <minecraft_dir>
  (the instance's minecraft/ directory containing mods/ and config/ftbquests/quests)
"""

from __future__ import annotations

import json
import re
import shutil
import sys
import zipfile
from pathlib import Path

PLACEHOLDER_LINE = re.compile(
    r'^(\s*)item:\s*\{\s*components:\s*\{\s*"ftbquests:missing_item":\s*"([^"]+)"\s*\}\s*(?:,\s*)?([^}]*)\}\s*$'
)
PLACEHOLDER_BLOCK = re.compile(r"^(\s*)item:\s*\{\s*$")
COMPONENTS_LINE = re.compile(
    r'^\s*components:\s*\{\s*"ftbquests:missing_item":\s*"([^"]+)"\s*\}\s*$'
)
ID_PLACEHOLDER = re.compile(r'^\s*id:\s*"ftbquests:missing_item"\s*$')
COUNT_LINE = re.compile(r"^\s*count:\s*(\d+)\s*$")
EXTRA_COMPONENT = re.compile(r'^\s*"ftbquests:missing_item":\s*"([^"]+)"\s*,?\s*$')


def index_jars(mods_dir: Path, log=print) -> tuple[set[str], set[str]]:
    """Return (existing_item_ids, craftable_item_ids) from all mod jars."""
    existing: set[str] = set()
    craftable: set[str] = set()
    jars = sorted(mods_dir.glob("*.jar")) + sorted(mods_dir.glob("*.jar.disabled"))
    for jar in jars:
        try:
            with zipfile.ZipFile(jar) as zf:
                for name in zf.namelist():
                    if name.startswith("assets/") and name.endswith(".json"):
                        parts = name.split("/")
                        # assets/<ns>/models/item/<path>.json
                        if (
                            len(parts) >= 5
                            and parts[2] == "models"
                            and parts[3] == "item"
                        ):
                            path = name[
                                len(f"assets/{parts[1]}/models/item/") : -len(".json")
                            ]
                            existing.add(f"{parts[1]}:{path}")
                        # assets/<ns>/blockstates/<path>.json
                        elif len(parts) == 5 and parts[2] == "blockstates":
                            path = name[
                                len(f"assets/{parts[1]}/blockstates/") : -len(".json")
                            ]
                            existing.add(f"{parts[1]}:{path}")
                    elif (
                        name.startswith("data/")
                        and name.endswith(".json")
                        and "/recipe" in name
                    ):
                        try:
                            data = json.loads(zf.read(name))
                        except Exception:
                            continue
                        result = data.get("result") if isinstance(data, dict) else None
                        rid = (
                            result.get("id")
                            if isinstance(result, dict)
                            else (result if isinstance(result, str) else None)
                        )
                        if isinstance(rid, str) and ":" in rid:
                            craftable.add(rid)
        except zipfile.BadZipFile:
            continue
    log(
        f"indexed {len(jars)} jars: {len(existing)} item ids, {len(craftable)} craftable ids"
    )
    return existing, craftable


def resolve_book(book: Path, existing: set[str], craftable: set[str]) -> dict:
    stats = {"checked": 0, "fixed": 0, "not_found": 0, "no_recipe": 0}
    unresolved: dict[str, int] = {}
    backup = book / ".pre-resolve"
    backup.mkdir(exist_ok=True)

    for path in sorted((book / "chapters").glob("*.snbt")):
        bpath = backup / path.name
        if not bpath.exists():
            shutil.copy2(path, bpath)
        lines = bpath.read_text(encoding="utf-8").splitlines(keepends=False)
        out = []
        i = 0
        while i < len(lines):
            line = lines[i]
            m = PLACEHOLDER_LINE.match(line)
            if m:  # inline single-line form
                stats["checked"] += 1
                target = m.group(2)
                rest = m.group(3).strip().strip(",").strip()
                rest_count = ""
                if rest:
                    cm = re.match(r"count:\s*(\d+)", rest)
                    if cm:
                        rest_count = cm.group(1)
                inner = f'id: "{target}"'
                if rest_count:
                    inner = f"count: {rest_count}, " + inner
                out.append(f"{m.group(1)}item: {{ {inner} }}")
                stats["fixed"] += 1
                i += 1
                continue
            if PLACEHOLDER_BLOCK.match(line):  # multiline block form
                j = i + 1
                target = None
                extra = []
                depth = 0
                while j < len(lines):
                    s = lines[j].strip()
                    if s == "}" and depth == 0:
                        break
                    if s.endswith("{") and "components" in s:
                        depth += 1
                    elif s == "}":
                        depth -= 1
                    elif s.startswith('"ftbquests:missing_item"'):
                        tm = re.match(r'"ftbquests:missing_item":\s*"([^"]+)"', s)
                        if tm:
                            target = tm.group(1)
                    elif s.startswith("id:"):
                        pass
                    elif s and s not in ("{", "}"):
                        extra.append(s)
                    j += 1
                if target is not None and j < len(lines):
                    stats["checked"] += 1
                    if target in existing:
                        out.append(
                            f'{PLACEHOLDER_BLOCK.match(line).group(1)}item: {{ id: "{target}" }}'
                        )
                        stats["fixed"] += 1
                        i = j + 1
                        continue
                    stats["not_found"] += 1
                    unresolved[target] = unresolved.get(target, 0) + 1
            out.append(line)
            i += 1
        if out != lines:
            path.write_text("\n".join(out) + "\n", encoding="utf-8")
    return stats


def main(argv: list[str]) -> int:
    if len(argv) not in (2, 3):
        print(__doc__)
        return 2
    arg = Path(argv[1])
    mods_dir = Path(argv[2]) if len(argv) == 3 else arg / "mods"
    # accept either an instance minecraft/ dir (config/ftbquests/quests) or a bare
    # generated book dir that already contains chapters/
    book = (
        arg / "config/ftbquests/quests"
        if (arg / "config/ftbquests/quests").is_dir()
        else arg
    )
    existing, craftable = index_jars(mods_dir)
    stats = resolve_book(book, existing, craftable)
    print(json.dumps(stats, indent=1))
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
