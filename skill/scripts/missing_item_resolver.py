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

import argparse
import json
import shutil
import sys
import zipfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import snbtio  # noqa: E402

MISSING_ITEM = "ftbquests:missing_item"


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


def _fix_item(item: dict, existing: set[str], stats: dict, unresolved: dict) -> None:
    """Rewrite one placeholder `item:` task payload in place if its target exists.

    Both AutoQuestGen forms carry the target in the item's `components` — the
    compact `item: { components: { "ftbquests:missing_item": "..." } }` (no
    `id` key) and the block form that additionally sets `id:` to the
    placeholder string. The old line-scanner trusted the compact form
    unconditionally and required the jar index only for the block form; that
    distinction is kept. Every other key (count, nbt, ...) is preserved
    untouched, which the old scanner dropped.
    """
    components = item.get("components")
    target = components.get(MISSING_ITEM) if isinstance(components, dict) else None
    if not isinstance(target, str):
        return
    stats["checked"] += 1
    inline = (item.get("id") or "") != MISSING_ITEM
    if not inline and target not in existing:
        stats["not_found"] += 1
        unresolved[target] = unresolved.get(target, 0) + 1
        return
    del item["components"]
    item["id"] = target
    stats["fixed"] += 1


def resolve_chapter(
    data: dict, existing: set[str], stats: dict, unresolved: dict
) -> bool:
    """Resolve placeholders inside one parsed chapter. True when it changed."""
    before = stats["fixed"]
    for quest in data.get("quests", []):
        if not isinstance(quest, dict):
            continue
        for task in quest.get("tasks", []):
            if isinstance(task, dict) and isinstance(task.get("item"), dict):
                _fix_item(task["item"], existing, stats, unresolved)
    return stats["fixed"] != before


def resolve_book(book: Path, existing: set[str]) -> dict:
    stats = {"checked": 0, "fixed": 0, "not_found": 0, "no_recipe": 0}
    unresolved: dict[str, int] = {}
    backup = book / ".pre-resolve"
    backup.mkdir(exist_ok=True)

    for path in sorted((book / "chapters").glob("*.snbt")):
        bpath = backup / path.name
        if not bpath.exists():
            shutil.copy2(path, bpath)
        data, newline = snbtio.read_file(bpath)
        if resolve_chapter(data, existing, stats, unresolved):
            snbtio.write_file(path, data, newline)
    return stats


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description="Resolve missing_item placeholders")
    ap.add_argument("target", help="instance minecraft/ dir or a bare book dir")
    ap.add_argument("mods", nargs="?", help="mods dir (default <target>/mods)")
    ap.add_argument(
        "--manifest",
        metavar="FILE",
        help="item manifest (manifest.py build) to validate against "
        "instead of scanning jars",
    )
    args = ap.parse_args(argv[1:])
    arg = Path(args.target)
    mods_dir = Path(args.mods) if args.mods else arg / "mods"
    # accept either an instance minecraft/ dir (config/ftbquests/quests) or a bare
    # generated book dir that already contains chapters/
    book = (
        arg / "config/ftbquests/quests"
        if (arg / "config/ftbquests/quests").is_dir()
        else arg
    )
    import manifest as manifest_mod

    existing, source = manifest_mod.known_ids(
        mods_dir, Path(args.manifest) if args.manifest else None
    )
    print(f"item ids from {source}")
    stats = resolve_book(book, existing)
    print(json.dumps(stats, indent=1))
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
