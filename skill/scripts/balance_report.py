#!/usr/bin/env python3
"""Offline reward-balance report for FTB Quests books.

REPORT ONLY — it never fails a book and is not part of the lint/layout gate
chain: exit is 0 whenever a report was produced. It reads what the SNBT
actually says and surfaces the numbers a human should eyeball after
generation (AutoQuestGen owns balance; see SKILL.md §Rewards):

  - xp payouts per chapter, against the book median (the generator's own
    curve is ~50 + 25 * chapter_index xp per quest, standard scale)
  - item reward counts, median-based outliers plus any stack-scale reward
  - reward tables: entry weights, loot_size, and how often empty_weight
    makes the crate pay nothing
  - quests that give nothing at all

Flags (lines prefixed `FLAG`) are review hints, not errors:

  xp outlier      reward xp >= 4x or <= 1/4x the book xp median
                  (needs >= 4 xp rewards for a stable median)
  item outlier    item count >= 6x the book median, or >= 64 (stack scale)
  stingy table    empty_weight is >= half the total weight mass — the
                  crate pays nothing at least half the time

Regex-based by design, same as snbt_lint.py: it reads the text FTB Quests
writes. Single-line `rewards: [{ ... }]` objects are not parsed.

Usage:  python balance_report.py <quests_dir> [--json]
Exit 0 = report produced (flags or not), 1 = no chapters found, 2 = usage.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import snbt_lint  # noqa: E402

QUEST_ID_AT = re.compile(r'^\t{2,3}id:\s*"([0-9A-F]{16})"')
XP_FIELD = re.compile(r"^\s*xp:\s*(\d+)", re.M)
XP_LEVELS_FIELD = re.compile(r"^\s*xp_levels:\s*(\d+)", re.M)
ITEM_ID = re.compile(r'item:\s*(?:\{[^\n]*?)?id:\s*"([^"]+)"')
COUNT_FIELD = re.compile(r"^\s*count:\s*(\d+)L?\s*$", re.M)
TABLE_REF = re.compile(r"^\s*table_id:\s*(\d+)L", re.M)
ORDER_INDEX = re.compile(r"^\s*order_index:\s*(-?\d+)", re.M)
# quest blocks: 2-tab braces containing 3-tab tasks/rewards/dependencies
# (same shape heuristic as layout_check/upconvert; excludes image entries)
QUEST_BLOCK = re.compile(r"^\t\t\{\n(.*?)^\t\t\}", re.M | re.S)
QUEST_BODY = re.compile(r"^\t{3}(?:tasks:|rewards:|dependencies:)", re.M)
IMAGE_BODY = re.compile(r"^\t{3}image:", re.M)
WEIGHT = re.compile(r"^\s*weight:\s*(\d+)", re.M)
EMPTY_WEIGHT = re.compile(r"^\s*empty_weight:\s*(\d+)", re.M)
LOOT_SIZE = re.compile(r"^\s*loot_size:\s*(\d+)", re.M)
TABLE_TYPES = ("loot", "choice", "random", "all_table")


def _median(values: list[int]) -> float:
    s = sorted(values)
    n = len(s)
    return s[n // 2] if n % 2 else (s[n // 2 - 1] + s[n // 2]) / 2


def _chapter_id(text: str) -> str:
    """A chapter's own id is the first object id in the file (snbt_lint)."""
    m = next(
        (
            m
            for m in snbt_lint.ID_LINE.finditer(text)
            if snbt_lint.looks_like_object_id(m.group(2))
        ),
        None,
    )
    return m.group(2) if m else ""


def _quest_id_above(text: str, reward_line: int) -> str:
    """The quest enclosing a reward object: the nearest quest-level id above."""
    lines = text.splitlines()
    indent = len(lines[reward_line - 1]) - len(lines[reward_line - 1].lstrip())
    for j in range(reward_line - 2, -1, -1):
        line = lines[j]
        if not line.strip():
            continue
        if len(line) - len(line.lstrip()) >= indent:
            continue  # same object or deeper (its own id, siblings)
        m = QUEST_ID_AT.match(line)
        if m:
            return m.group(1)
    return ""


def _container(text: str, reward_line: int) -> str:
    """`tasks` or `rewards` — the array the object sits in.

    `type: "item"` is ambiguous (both an item task and an item reward);
    only the enclosing container tells them apart.
    """
    lines = text.splitlines()
    indent = len(lines[reward_line - 1]) - len(lines[reward_line - 1].lstrip())
    for j in range(reward_line - 2, -1, -1):
        line = lines[j]
        if not line.strip():
            continue
        if len(line) - len(line.lstrip()) >= indent:
            continue
        if re.match(r"^\s*tasks:\s*[\[{]", line):
            return "tasks"
        if re.match(r"^\s*rewards:\s*[\[{]", line):
            return "rewards"
    return ""


def scan_rewards(
    texts: dict[str, str], tables: dict[int, str], lang_titles: dict[str, str]
) -> list[dict]:
    rewards: list[dict] = []
    for name, text in texts.items():
        for t, span, line_no in snbt_lint.type_objects(text):
            if t not in ("xp", "xp_levels", "item") and t not in TABLE_TYPES:
                continue
            im = snbt_lint.ID_LINE.search(span)
            rid = im.group(2) if im else "?"
            qid = _quest_id_above(text, line_no)
            container = _container(text, line_no)
            if t == "item" and container == "tasks":
                continue  # an item TASK, not a reward
            entry = {
                "chapter": name,
                "id": rid,
                "type": t,
                "quest": qid,
                "title": lang_titles.get(f"quest.{qid}", "") if qid else "",
            }
            if t == "xp":
                m = XP_FIELD.search(span)
                entry["value"] = int(m.group(1)) if m else 0
            elif t == "xp_levels":
                m = XP_LEVELS_FIELD.search(span)
                entry["value"] = int(m.group(1)) if m else 0
            elif t == "item":
                m = ITEM_ID.search(span)
                entry["item"] = m.group(1) if m else "?"
                cm = COUNT_FIELD.search(span)
                entry["value"] = int(cm.group(1)) if cm else 1
            else:
                tm = TABLE_REF.search(span)
                entry["value"] = None
                entry["table"] = (
                    tables.get(int(tm.group(1)), f"unresolved:{tm.group(1)}")
                    if tm
                    else "?"
                )
            rewards.append(entry)
    return rewards


def scan_tables(quests_dir: Path) -> tuple[dict[int, str], list[dict]]:
    """(table id -> stem) plus per-table stats."""
    ids: dict[int, str] = {}
    stats: list[dict] = []
    rt = quests_dir / "reward_tables"
    for tf in sorted(rt.glob("*.snbt")) if rt.is_dir() else []:
        text = tf.read_text(encoding="utf-8", errors="replace")
        im = re.search(r'^\s*id:\s*"([0-9A-F]{16})"', text, re.M)
        if im:
            ids[snbt_lint.table_long(im.group(1))] = tf.stem
        weights = [int(w) for w in WEIGHT.findall(text)]
        empty = next((int(m.group(1)) for m in EMPTY_WEIGHT.finditer(text)), 0)
        lm = LOOT_SIZE.search(text)
        total = empty + sum(weights)
        stats.append(
            {
                "name": tf.stem,
                "entries": len(weights),
                "weight_sum": sum(weights),
                "empty_weight": empty,
                "pays_nothing": (empty / total) if total else 0.0,
                "loot_size": int(lm.group(1)) if lm else None,
            }
        )
    return ids, stats


def report(quests_dir: Path) -> dict:
    chapters_dir = quests_dir / "chapters"
    chapter_files = sorted(chapters_dir.glob("*.snbt")) if chapters_dir.is_dir() else []
    if not chapter_files:
        return {"error": f"no chapter files under {chapters_dir}"}

    lang_titles: dict[str, str] = {}
    lang_dir = quests_dir / "lang"
    if lang_dir.is_dir():
        for f in sorted(lang_dir.glob("*.snbt")):
            text = f.read_text(encoding="utf-8", errors="replace")
            for m in snbt_lint.TITLE_VALUE.finditer(text):
                lang_titles[f"{m.group(1)}.{m.group(2)}"] = snbt_lint.STRIP_CODES.sub(
                    "", m.group(3)
                ).strip()

    texts = {
        p.name: p.read_text(encoding="utf-8", errors="replace") for p in chapter_files
    }
    tables, table_stats = scan_tables(quests_dir)
    rewards = scan_rewards(texts, tables, lang_titles)

    per_chapter = []
    for name in texts:
        text = texts[name]
        rs = [r for r in rewards if r["chapter"] == name]
        chapter_id = _chapter_id(text)
        per_chapter.append(
            {
                "chapter": name,
                "title": lang_titles.get(f"chapter.{chapter_id}", ""),
                "order_index": next(
                    (int(m.group(1)) for m in ORDER_INDEX.finditer(text)), None
                ),
                "quests": sum(
                    1
                    for b in QUEST_BLOCK.findall(text)
                    if QUEST_BODY.search(b) and not IMAGE_BODY.search(b)
                ),
                "xp": [r["value"] for r in rs if r["type"] == "xp"],
                "xp_levels": [r["value"] for r in rs if r["type"] == "xp_levels"],
                "items": [(r["item"], r["value"]) for r in rs if r["type"] == "item"],
                "tables": [r["table"] for r in rs if r["type"] in TABLE_TYPES],
            }
        )

    xp_values = [v for c in per_chapter for v in c["xp"]]
    item_values = [v for c in per_chapter for _i, v in c["items"]]
    xp_median = _median(xp_values) if xp_values else 0
    item_median = _median(item_values) if item_values else 0

    flags: list[dict] = []
    if len(xp_values) >= 4 and xp_median:
        for r in (r for r in rewards if r["type"] == "xp"):
            ratio = r["value"] / xp_median
            if ratio >= 4 or ratio <= 0.25:
                flags.append(
                    {
                        "kind": "xp outlier",
                        "chapter": r["chapter"],
                        "id": r["id"],
                        "quest": r["title"] or r["quest"],
                        "value": r["value"],
                        "ratio": round(ratio, 2),
                        "median": xp_median,
                    }
                )
    for r in (r for r in rewards if r["type"] == "item"):
        if (item_median and r["value"] >= 6 * item_median) or r["value"] >= 64:
            flags.append(
                {
                    "kind": "item outlier",
                    "chapter": r["chapter"],
                    "id": r["id"],
                    "quest": r["title"] or r["quest"],
                    "item": r["item"],
                    "value": r["value"],
                    "median": item_median,
                }
            )
    for t in table_stats:
        if t["pays_nothing"] >= 0.5:
            flags.append(
                {
                    "kind": "stingy table",
                    "table": t["name"],
                    "empty_weight": t["empty_weight"],
                    "weight_sum": t["weight_sum"],
                    "pays_nothing": round(t["pays_nothing"], 2),
                }
            )

    return {
        "book": str(quests_dir),
        "chapters": per_chapter,
        "summary": {
            "chapters": len(per_chapter),
            "quests": sum(c["quests"] for c in per_chapter),
            "xp_rewards": len(xp_values),
            "item_rewards": len(item_values),
            "table_rewards": sum(len(c["tables"]) for c in per_chapter),
            "xp_median": xp_median,
            "item_count_median": item_median,
        },
        "tables": table_stats,
        "flags": flags,
        "note": "report only — flags are review hints, not errors",
    }


def render(rep: dict) -> list[str]:
    if "error" in rep:
        return [f"error: {rep['error']}"]
    out = [f"== balance report: {rep['book']} =="]
    for c in rep["chapters"]:
        parts = [c["chapter"]]
        if c["title"]:
            parts.append(f"({c['title']})")
        if c["order_index"] is not None:
            parts.append(f"order={c['order_index']}")
        parts.append(
            f"quests={c['quests']} rewards: xp={len(c['xp'])}"
            f" item={len(c['items'])} table={len(c['tables'])}"
        )
        out.append("  " + "  ".join(parts))
        if c["xp"]:
            out.append(f"    xp: median={_median(c['xp']):g} values={sorted(c['xp'])}")
        if c["xp_levels"]:
            out.append(f"    xp_levels: values={sorted(c['xp_levels'])}")
        if c["items"]:
            items = ", ".join(f"{i}×{n}" for i, n in c["items"])
            out.append(
                f"    items: median={_median([v for _i, v in c['items']]):g}  {items}"
            )
        if c["tables"]:
            out.append(f"    tables: {', '.join(c['tables'])}")
    for t in rep["tables"]:
        total = t["weight_sum"] + t["empty_weight"]
        pays = f"{t['pays_nothing'] * 100:.0f}%" if total else "n/a"
        size = f" loot_size={t['loot_size']}" if t["loot_size"] else ""
        out.append(
            f"  table {t['name']}: {t['entries']} entries, weight sum "
            f"{t['weight_sum']}, empty_weight {t['empty_weight']} "
            f"(pays nothing ~{pays}){size}"
        )
    for f in rep["flags"]:
        if f["kind"] == "xp outlier":
            out.append(
                f"FLAG {f['chapter']} reward {f['id']} (quest "
                f'"{f["quest"]}"): {f["value"]} xp = {f["ratio"]}x book '
                f"median {f['median']:g}"
            )
        elif f["kind"] == "item outlier":
            out.append(
                f"FLAG {f['chapter']} reward {f['id']} (quest "
                f'"{f["quest"]}"): {f["item"]} ×{f["value"]} (book median '
                f"{f['median']:g})"
            )
        else:
            out.append(
                f"FLAG table {f['table']}: empty_weight {f['empty_weight']} "
                f"vs weight sum {f['weight_sum']} — pays nothing ~"
                f"{f['pays_nothing'] * 100:.0f}% of the time"
            )
    s = rep["summary"]
    out.append(
        f"== summary: {s['chapters']} chapters, {s['quests']} quests, "
        f"{s['xp_rewards']} xp + {s['item_rewards']} item + "
        f"{s['table_rewards']} table reward(s); xp median {s['xp_median']:g}, "
        f"item-count median {s['item_count_median']:g} =="
    )
    out.append(f"== {len(rep['flags'])} flag(s) — report only, exit is always 0 ==")
    return out


def main(argv: list[str]) -> int:
    args_list = [a for a in argv[1:] if not a.startswith("--")]
    if len(args_list) != 1:
        print(__doc__)
        return 2
    rep = report(Path(args_list[0]))
    if "--json" in argv[1:]:
        print(json.dumps(rep, indent=1))
    else:
        for line in render(rep):
            print(line)
    return 0 if "error" not in rep else 1


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
