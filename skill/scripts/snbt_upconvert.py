#!/usr/bin/env python3
"""Upconvert AutoQuestGen's 1.20.1-format FTB Quests SNBT to the 1.21 format.

AutoQuestGen 7.13 targets the Minecraft 1.20.1 FTB Quests format (see its
`_unsupported_version_note`). FTB Quests 2101.x on 1.21.1 writes different
field shapes. Every conversion below was confirmed against the pack's real,
working 1.21.1 book (aero smp, FTB Quests 2101.1.40):

  Text localization (all inline text -> lang/en_us.snbt):
    quest   title / subtitle / description  -> quest.<id>.title / .quest_subtitle / .quest_desc
    chapter title / subtitle                -> chapter.<id>.title / .subtitle
    task    title                           -> task.<id>.title
    chapter_groups.snbt group title         -> chapter_group.<id>.title
    data.snbt inline book `title`           -> dropped (1.21 book has no inline title)

  Item/icon object forms:
    item: "modid:name"  -> item: { id: "modid:name" }   (tasks, rewards, tables)
    icon: "modid:name"  -> icon: { id: "modid:name" }   (chapters, tables, data.snbt)

  data.snbt also gains `fallback_locale: "en_us"` (the 1.21 book carries it).

Everything else (shapes, checkmark/kill/xp/choice types, entity strings,
dependency arrays, can_repeat/repeat_cooldown) matched between the two books
and is left untouched.

Usage: python snbt_upconvert.py <book_dir>   # dir with chapters/, chapter_groups.snbt, data.snbt
Originals are backed up to <book_dir>/.pre-upconvert/ on first run.
"""

from __future__ import annotations

import re
import shutil
import sys
from pathlib import Path

HEX = re.compile(r"[0-9A-F]{16}")
ID_AT = re.compile(r'^(\t+)id:\s*"([^"]+)"')
TITLE_AT = re.compile(r'^(\t+)title:\s*"(.*)"\s*$')
SUBTITLE_AT = re.compile(r'^(\t+)subtitle:\s*"(.*)"\s*$')
ITEM_LINE = re.compile(r'^(\s*)item:\s*"([^"]+)"\s*$')
ICON_LINE = re.compile(r'^(\s*)icon:\s*"([^"]+)"\s*$')
DESC_START = re.compile(r"^(\t+)description:\s*\[")
QUOTED = re.compile(r'"((?:[^"\\]|\\.)*)"')


def snbt_escape(text: str) -> str:
    return text.replace("\\", "\\\\").replace('"', '\\"')


def collect_desc_body(
    lines: list[str], start: int, indent: str
) -> tuple[list[str], int]:
    """Collect quoted strings of a description array; returns (strings, next_index)."""
    first = lines[start]
    rest = first[len(indent) + len("description:") :]
    if "]" in rest:  # single line: description: [...]
        inner = rest[rest.index("[") + 1 : rest.rindex("]")]
        return list(QUOTED.findall(inner)), start + 1
    body: list[str] = []
    j = start + 1
    while j < len(lines) and not lines[j].startswith(indent + "]"):
        body.extend(QUOTED.findall(lines[j]))
        j += 1
    return body, j + 1


def scan_chapter(path: Path) -> tuple[dict, list[str]]:
    """Returns (lang_entries, new_lines) for one chapter file."""
    text = path.read_text(encoding="utf-8")
    lines = text.splitlines(keepends=False)
    lang: dict[str, str] = {}
    drop = set()  # line indexes to remove
    replace: dict[int, str] = {}

    # ---- chapter-level fields (indent 1) ----
    chapter_id = next(
        (
            m.group(2)
            for m in (ID_AT.match(l) for l in lines)
            if m and len(m.group(1)) == 1 and HEX.fullmatch(m.group(2))
        ),
        None,
    )
    for i, line in enumerate(lines):
        if chapter_id:
            m = TITLE_AT.match(line)
            if m and m.group(1) == "\t":
                lang[f"chapter.{chapter_id}.title"] = m.group(2)
                drop.add(i)
                continue
            m = SUBTITLE_AT.match(line)
            if m and m.group(1) == "\t":
                lang[f"chapter.{chapter_id}.subtitle"] = m.group(2)
                drop.add(i)
                continue

    # ---- quest objects: blocks delimited by exact "\t\t{" .. "\t\t}" ----
    i = 0
    while i < len(lines):
        if lines[i].rstrip() != "\t\t{":
            i += 1
            continue
        j = i + 1
        while j < len(lines) and lines[j].rstrip() != "\t\t}":
            j += 1
        block = lines[i + 1 : j]
        is_image = any(re.match(r"^\t{3}image:", l) for l in block)
        is_quest = any(
            re.match(r"^\t{3}(tasks:|rewards:|dependencies:)", l) for l in block
        )
        if not is_quest or is_image:
            i = j
            continue
        quest_id = next(
            (
                m.group(2)
                for m in (ID_AT.match(l) for l in block)
                if m and len(m.group(1)) == 3 and HEX.fullmatch(m.group(2))
            ),
            None,
        )
        if quest_id:
            for k, l in enumerate(block):
                m = TITLE_AT.match(l)
                if m and len(m.group(1)) == 3:
                    lang[f"quest.{quest_id}.title"] = m.group(2)
                    drop.add(i + 1 + k)
                m = SUBTITLE_AT.match(l)
                if m and len(m.group(1)) == 3:
                    lang[f"quest.{quest_id}.quest_subtitle"] = m.group(2)
                    drop.add(i + 1 + k)
        # description block (3-tab) anywhere in quest
        for k, l in enumerate(block):
            m = DESC_START.match(l)
            if m and len(m.group(1)) == 3:
                body, nxt = collect_desc_body(block, k, "\t\t\t")
                if quest_id:
                    lang[f"quest.{quest_id}.quest_desc"] = body
                for kk in range(k, nxt):
                    drop.add(i + 1 + kk)
                break
        # task titles: pairs of (hex id, title) at 4- or 5-tab depth inside block
        tids: list[tuple[int, str, str]] = []  # (block index, indent, id)
        for k, l in enumerate(block):
            m = ID_AT.match(l)
            if m and HEX.fullmatch(m.group(2)) and len(m.group(1)) in (4, 5):
                tids.append((k, m.group(1), m.group(2)))
        for k, ind, tid in tids:
            for kk in range(k + 1, min(k + 8, len(block))):
                l = block[kk]
                mt = TITLE_AT.match(l)
                if mt and mt.group(1) == ind:
                    lang[f"task.{tid}.title"] = mt.group(2)
                    drop.add(i + 1 + kk)
                    break
                if ID_AT.match(l) and HEX.fullmatch(ID_AT.match(l).group(2)):
                    break
        i = j

    new_lines = [l for n, l in enumerate(lines) if n not in drop]
    return lang, new_lines


def scan_groups(path: Path) -> tuple[dict, list[str]]:
    lines = path.read_text(encoding="utf-8").splitlines(keepends=False)
    lang: dict[str, str] = {}
    drop = set()
    last_id = None
    for i, line in enumerate(lines):
        m = ID_AT.match(line)
        if m and len(m.group(1)) == 3 and HEX.fullmatch(m.group(2)):
            last_id = m.group(2)
        m = TITLE_AT.match(line)
        if m and len(m.group(1)) == 3 and last_id:
            lang[f"chapter_group.{last_id}.title"] = m.group(2)
            drop.add(i)
    return lang, [l for n, l in enumerate(lines) if n not in drop]


def fix_data_snbt(path: Path) -> list[str]:
    lines = path.read_text(encoding="utf-8").splitlines(keepends=False)
    out = []
    notes = []
    for line in lines:
        m = ICON_LINE.match(line)
        if m:
            out.append(f'{m.group(1)}icon: {{ id: "{m.group(2)}" }}')
            notes.append("icon -> object form")
            continue
        if TITLE_AT.match(line) and line.startswith("\t"):
            notes.append("inline book title dropped")
            continue
        out.append(line)
    if not any("fallback_locale" in l for l in out):
        out.insert(1, '\tfallback_locale: "en_us"')
        notes.append("added fallback_locale")
    path.write_text("\n".join(out) + "\n", encoding="utf-8")
    return notes


def fix_items_icons(lines: list[str]) -> tuple[list[str], int]:
    n = 0
    for i, line in enumerate(lines):
        m = ITEM_LINE.match(line)
        if m:
            lines[i] = f'{m.group(1)}item: {{ id: "{m.group(2)}" }}'
            n += 1
            continue
        m = ICON_LINE.match(line)
        if m:
            lines[i] = f'{m.group(1)}icon: {{ id: "{m.group(2)}" }}'
            n += 1
    return lines, n


def write_lang(book: Path, entries: dict[str, str]) -> None:
    lang_dir = book / "lang"
    lang_dir.mkdir(exist_ok=True)
    path = lang_dir / "en_us.snbt"
    existing = path.read_text(encoding="utf-8") if path.exists() else ""
    additions = []
    for key in sorted(entries):
        if key + ":" in existing:
            continue
        value = entries[key]
        if isinstance(value, list):
            arr = ", ".join('"' + snbt_escape(v) + '"' for v in value)
            additions.append(f"\t{key}: [{arr}]")
        else:
            additions.append(f'\t{key}: "{snbt_escape(value)}"')
    if additions:
        body = "{\n" + "\n".join(additions) + "\n}\n"
        if existing:
            # append inside the braces
            path.write_text(
                existing.rstrip().removesuffix("}")
                + ",\n"
                + "\n".join(additions)
                + "\n}\n",
                encoding="utf-8",
            )
        else:
            path.write_text(body, encoding="utf-8")


def merge_lang(book: Path, entries: dict) -> None:
    lang_dir = book / "lang"
    lang_dir.mkdir(exist_ok=True)
    path = lang_dir / "en_us.snbt"
    existing = path.read_text(encoding="utf-8") if path.exists() else ""
    flat = {k: v for k, v in entries.items() if not isinstance(v, list)}
    arrays = {k: v for k, v in entries.items() if isinstance(v, list)}
    add = []
    for key in sorted(list(flat) + list(arrays)):
        if key in existing:
            continue
        v = entries[key]
        if isinstance(v, list):
            add.append(
                f"\t{key}: [" + ", ".join(f'"{snbt_escape(s)}"' for s in v) + "]"
            )
        else:
            add.append(f'\t{key}: "{snbt_escape(v)}"')
    if not add:
        return
    if existing:
        path.write_text(
            existing.rstrip().removesuffix("}") + ",\n" + ",\n".join(add) + "\n}\n",
            encoding="utf-8",
        )
    else:
        path.write_text("{\n" + ",\n".join(add) + "\n}\n", encoding="utf-8")


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print(__doc__)
        return 2
    book = Path(argv[1])
    backup = book / ".pre-upconvert"
    backup.mkdir(exist_ok=True)

    lang_entries: dict[str, object] = {}
    total_fields = 0

    for sub in ("chapters", "reward_tables"):
        d = book / sub
        if not d.is_dir():
            continue
        for path in sorted(d.glob("*.snbt")):
            bpath = backup / sub / path.name
            bpath.parent.mkdir(exist_ok=True)
            if not bpath.exists():
                shutil.copy2(path, bpath)
            lines = bpath.read_text(encoding="utf-8").splitlines(keepends=False)
            lines, n = fix_items_icons(lines)
            if sub == "chapters":
                chapter_lang, lines = scan_chapter(bpath)
                lang_entries.update(chapter_lang)
                path.write_text("\n".join(lines) + "\n", encoding="utf-8")
            else:
                path.write_text("\n".join(lines) + "\n", encoding="utf-8")
            total_fields += n
            print(f"{sub}/{path.name}: {n} item/icon fix(es)")

    groups = book / "chapter_groups.snbt"
    if groups.exists():
        bpath = backup / "chapter_groups.snbt"
        if not bpath.exists():
            shutil.copy2(groups, bpath)
        glang, glines = scan_groups(bpath)
        glines, n = fix_items_icons(glines)
        lang_entries.update(glang)
        groups.write_text("\n".join(glines) + "\n", encoding="utf-8")
        print(
            f"chapter_groups.snbt: {n} item/icon fix(es), {len(glang)} group title(s)"
        )

    data = book / "data.snbt"
    if data.exists():
        bpath = backup / "data.snbt"
        if not bpath.exists():
            shutil.copy2(data, bpath)
        notes = fix_data_snbt(bpath)
        print(f"data.snbt: {', '.join(notes)}")

    if lang_entries:
        merge_lang(book, lang_entries)
        print(f"lang/en_us.snbt: {len(lang_entries)} key(s)")

    print(f"total: {total_fields} item/icon fixes")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
