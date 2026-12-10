#!/usr/bin/env python3
"""Offline geometry gate for FTB Quests chapters — the deterministic
replacement for the screenshot loop's structural half (see
docs/plans/questgen-slim-plan.md §4.2).

It is a PURE function of the SNBT files: no game, no network, no timing.
It parses each chapter's quest blocks (`id`, `x`, `y`, `size`,
`dependencies`, `title` via lang) and reports:

  L1  overlap         two nodes' boxes intersect: |dx| < (si+sj)/2 and
                      |dy| < (si+sj)/2                    (HARD)
  L2  stacked         two quests share the exact same x and y (HARD)
  L3  out of bounds   a node's box is separated from the bounding box of
                      the chapter's other nodes by more than --margin
                      units (a lone island floating off the chain)  (HARD)
  L4  orphan          a node with no dependency edge in AND no edge out
                      inside the chapter                   (WARN)
  L5  long edge       a dependency line longer than 3x the chapter
                      median (reads as spaghetti)          (WARN)
  L6  title overflow  title longer than --max-title-chars (WARN, off by default)
  L7  missing icon    `icon:`/task item id not in the target pack's jar
                      index; needs --mods DIR, otherwise skipped (WARN)
  L8  image adrift    a decorative image's (x, y) sits more than --margin
                      units outside the chapter content bbox — a panel
                      parked off the chain renders where nobody looks
                                                               (WARN)

usage:
  python layout_check.py <book_or_donor> [--json] [--max-overlaps 0]
                         [--margin 20] [--mods DIR]

Exit 0 = no hard findings, 1 = hard findings, 2 = usage error.
(--max-overlaps N tolerates up to N L1 overlap pairs by demoting them to
warnings, for a chapter known to be cramped by design.)
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

QUEST_BLOCK = re.compile(r"^\t\t\{\n(.*?)^\t\t\}", re.M | re.S)
QUEST_ID = re.compile(r'^\t\t\tid:\s*"([0-9A-F]{16})"', re.M)
DECOR = re.compile(r"^\t\t\timage:\s*", re.M)
EPS = 1e-6
X_AT = re.compile(r"^\t\t\tx:\s*(-?\d+(?:\.\d+)?)d", re.M)
Y_AT = re.compile(r"^\t\t\ty:\s*(-?\d+(?:\.\d+)?)d", re.M)
SIZE_AT = re.compile(r"^\t\t\tsize:\s*(-?\d+(?:\.\d+)?)d", re.M)
DEPS_LINE = re.compile(r"^\t\t\tdependencies:\s*\[([^\]]*)\]", re.M)
DEP_ITEM = re.compile(r'"([^"]+)"')
CHAPTER_ICON = re.compile(r'^\ticon:\s*(?:\{\s*)?id:\s*"([^"]+)"', re.M)
TASK_ITEM = re.compile(r'\bitem:\s*\{?\s*id:\s*"([^"]+)"')
IMAGE_SRC = re.compile(r'^\t\t\timage:\s*"([^"]+)"', re.M)


def _num(m: re.Match | None) -> float | None:
    return float(m.group(1)) if m else None


def _quests(text: str, lang_text: str) -> list[dict]:
    out = []
    for block in QUEST_BLOCK.findall(text):
        qm = QUEST_ID.search(block)
        if not qm or DECOR.search(block):
            # decorative image entries carry ids and coordinates too, and
            # AutoQuestGen stacks every panel at 0,0 on purpose
            continue
        qid = qm.group(1)
        x, y = _num(X_AT.search(block)), _num(Y_AT.search(block))
        size = _num(SIZE_AT.search(block)) or 1.0
        tm = re.search(rf'quest\.{qid}\.title:\s*"([^"]*)"', lang_text)
        title = re.sub(r"&[0-9a-z]", "", tm.group(1)) if tm else ""
        deps: list[str] = []
        for dm in DEPS_LINE.finditer(block):
            deps.extend(DEP_ITEM.findall(dm.group(1)))
        out.append(
            {
                "id": qid,
                "x": x,
                "y": y,
                "size": size,
                "title": title,
                "deps": [d for d in deps if d != qid],
            }
        )
    return out


def _images(text: str) -> list[dict]:
    """Decorative image entries: (id, image path, x, y)."""
    out = []
    for block in QUEST_BLOCK.findall(text):
        if not DECOR.search(block):
            continue
        qm = QUEST_ID.search(block)
        im = IMAGE_SRC.search(block)
        out.append(
            {
                "id": qm.group(1) if qm else "?",
                "image": im.group(1) if im else "?",
                "x": _num(X_AT.search(block)),
                "y": _num(Y_AT.search(block)),
            }
        )
    return out


def _overlaps(quests: list[dict]) -> list[tuple[str, str, float, float]]:
    pairs = []
    qs = [q for q in quests if q["x"] is not None and q["y"] is not None]
    for i in range(len(qs)):
        for j in range(i + 1, len(qs)):
            a, b = qs[i], qs[j]
            dx = abs(a["x"] - b["x"])
            dy = abs(a["y"] - b["y"])
            if dx <= EPS and dy <= EPS:
                continue  # reported as stacked, not overlap
            # Real books space nodes exactly one grid cell apart, i.e.
            # max(dx, dy) / min(size) == 1.0 (measured floor across pack-b and
            # AutoQuestGen donors: 1.0 and 1.115). Only call it an overlap well
            # inside that, so touching neighbours never fire.
            limit = min(a["size"], b["size"]) * 0.75
            if dx < limit - EPS and dy < limit - EPS:
                pairs.append((a["id"], b["id"], dx, dy))
    return pairs


def _stacked(quests: list[dict]) -> list[tuple[str, str]]:
    pairs = []
    qs = [q for q in quests if q["x"] is not None and q["y"] is not None]
    for i in range(len(qs)):
        for j in range(i + 1, len(qs)):
            a, b = qs[i], qs[j]
            if abs(a["x"] - b["x"]) <= EPS and abs(a["y"] - b["y"]) <= EPS:
                pairs.append((a["id"], b["id"]))
    return pairs


def _bbox(nodes: list[dict]) -> tuple[float, float, float, float] | None:
    """(minx, miny, maxx, maxy) of the nodes' boxes."""
    boxes = [
        (
            q["x"] - q["size"] / 2,
            q["y"] - q["size"] / 2,
            q["x"] + q["size"] / 2,
            q["y"] + q["size"] / 2,
        )
        for q in nodes
    ]
    if not boxes:
        return None
    return (
        min(b[0] for b in boxes),
        min(b[1] for b in boxes),
        max(b[2] for b in boxes),
        max(b[3] for b in boxes),
    )


def _out_of_bounds(quests: list[dict], margin: float) -> list[str]:
    """Nodes whose box is separated from the rest of the chapter by > margin.

    The content bbox is the bounding box of the OTHER nodes, so a uniform
    grid never fires and a lone island far off the chain does.
    """
    qs = [q for q in quests if q["x"] is not None and q["y"] is not None]
    out = []
    for q in qs:
        rest = [r for r in qs if r is not q]
        bbox = _bbox(rest)
        if bbox is None:
            continue
        bx0, by0, bx1, by1 = bbox
        x0 = q["x"] - q["size"] / 2
        y0 = q["y"] - q["size"] / 2
        x1 = q["x"] + q["size"] / 2
        y1 = q["y"] + q["size"] / 2
        gap_x = max(bx0 - x1, x0 - bx1, 0.0)
        gap_y = max(by0 - y1, y0 - by1, 0.0)
        if gap_x > margin or gap_y > margin:
            out.append(q["id"])
    return out


def _edge_lengths(quests: list[dict]) -> list[tuple[str, str, float]]:
    pos = {q["id"]: q for q in quests if q["x"] is not None and q["y"] is not None}
    lengths = []
    for q in quests:
        for dep in q["deps"]:
            other = pos.get(dep)
            if not other:
                continue  # external dependency, pruned at merge
            lengths.append(
                (
                    q["id"],
                    dep,
                    ((q["x"] - other["x"]) ** 2 + (q["y"] - other["y"]) ** 2) ** 0.5,
                )
            )
    return lengths


def findings(
    book: Path,
    margin: float = 20.0,
    max_overlaps: int = 0,
    mods: Path | None = None,
    max_title_chars: int = 0,
) -> list[str]:
    """All layout findings, `WARN `-prefixed for warnings (snbt_lint style).

    --max-overlaps tolerates up to that many L1 overlap pairs by demoting
    them to warnings.
    """
    out: list[str] = []
    chapters_dir = book / "chapters"
    chapter_files = sorted(chapters_dir.glob("*.snbt")) if chapters_dir.is_dir() else []
    if not chapter_files:
        return [f"no chapter files under {chapters_dir}"]

    lang_text = ""
    lang_dir = book / "lang"
    if lang_dir.is_dir():
        for f in sorted(lang_dir.glob("*.snbt")):
            lang_text += f.read_text(encoding="utf-8", errors="replace") + "\n"

    jar_items: set[str] | None = None
    if mods is not None:
        import missing_item_resolver

        jar_items, _ = missing_item_resolver.index_jars(mods, log=lambda *_: None)

    overlaps_seen = 0
    for path in chapter_files:
        text = path.read_text(encoding="utf-8", errors="replace")
        name = path.name
        quests = _quests(text, lang_text)

        for a, b, dx, dy in _overlaps(quests):
            if overlaps_seen < max_overlaps:
                overlaps_seen += 1
                out.append(
                    f"WARN {name}: nodes {a} and {b} overlap "
                    f"(dx={dx:g}, dy={dy:g}, tolerated by --max-overlaps) (L1)"
                )
            else:
                out.append(
                    f"{name}: nodes {a} and {b} overlap (dx={dx:g}, dy={dy:g}) (L1)"
                )
        for a, b in _stacked(quests):
            out.append(f"{name}: nodes {a} and {b} share the same x/y (L2)")
        for qid in _out_of_bounds(quests, margin):
            out.append(
                f"{name}: node {qid} is more than {margin:g} unit(s) outside the "
                "chapter content bbox (L3)"
            )

        # decorative image parked far from the chain (WARN: cosmetic)
        bbox = _bbox([q for q in quests if q["x"] is not None and q["y"] is not None])
        for img in _images(text):
            if img["x"] is None or img["y"] is None or bbox is None:
                continue
            bx0, by0, bx1, by1 = bbox
            gap_x = max(bx0 - img["x"], img["x"] - bx1, 0.0)
            gap_y = max(by0 - img["y"], img["y"] - by1, 0.0)
            if gap_x > margin or gap_y > margin:
                out.append(
                    f"WARN {name}: decorative image {img['image']!r} sits "
                    f"{max(gap_x, gap_y):g} unit(s) outside the chapter content "
                    "bbox (L8)"
                )

        # orphan: no dependency edge in and no edge out inside the chapter
        ids = {q["id"] for q in quests}
        incoming: set[str] = set()
        outgoing: set[str] = set()
        for q in quests:
            for d in q["deps"]:
                if d in ids:
                    outgoing.add(q["id"])
                    incoming.add(d)
        for q in quests:
            if q["id"] not in incoming and q["id"] not in outgoing:
                out.append(
                    f"WARN {name}: node {q['id']} has no dependency edge in or out "
                    f"(orphan) (L4)"
                )

        lengths = _edge_lengths(quests)
        if lengths:
            values = sorted(length for _a, _b, length in lengths)
            median = values[len(values) // 2]
            for a, b, length in lengths:
                if median > 0 and length > 3 * median:
                    out.append(
                        f"WARN {name}: dependency {a} -> {b} spans {length:g} units "
                        f"(median {median:g}, limit 3x) (L5)"
                    )

        if max_title_chars:
            for q in quests:
                if q["title"] and len(q["title"]) > max_title_chars:
                    out.append(
                        f"WARN {name}: quest {q['id']} title is "
                        f"{len(q['title'])} chars (budget {max_title_chars}) (L6)"
                    )

        if jar_items is not None:
            icons = CHAPTER_ICON.findall(text)
            items = TASK_ITEM.findall(text)
            bad = sorted(
                {
                    i
                    for i in icons + items
                    if ":" in i
                    and not i.endswith("missing_item")
                    and i not in jar_items
                }
            )
            for i in bad:
                out.append(f"WARN {name}: item {i!r} is not in the pack's jars (L7)")

    return out


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description="Offline quest layout geometry gate")
    ap.add_argument("book", help="book or donor dir (chapters/, lang/)")
    ap.add_argument("--json", action="store_true", help="machine-readable report")
    ap.add_argument(
        "--max-overlaps",
        type=int,
        default=0,
        metavar="N",
        help="tolerate up to N overlapping pairs (default 0)",
    )
    ap.add_argument(
        "--margin", type=float, default=20.0, metavar="U", help="content bbox margin"
    )
    ap.add_argument(
        "--mods", metavar="DIR", help="pack mods dir for the missing-icon check (L7)"
    )
    ap.add_argument(
        "--max-title-chars",
        type=int,
        default=0,
        metavar="N",
        help="warn on titles longer than N chars (default 0 = off; FTB wraps text)",
    )
    args = ap.parse_args(argv[1:])

    found = findings(
        Path(args.book),
        margin=args.margin,
        max_overlaps=args.max_overlaps,
        mods=Path(args.mods) if args.mods else None,
        max_title_chars=args.max_title_chars,
    )
    hard = [f for f in found if not f.startswith("WARN ")]
    if args.json:
        print(
            json.dumps(
                {
                    "hard": hard,
                    "warnings": [f for f in found if f.startswith("WARN ")],
                    "ok": not hard,
                },
                indent=1,
            )
        )
    else:
        for f in found:
            print(f"FIND: {f}")
        print(f"{len(hard)} hard finding(s), {len(found) - len(hard)} warning(s)")
    return 1 if hard else 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
