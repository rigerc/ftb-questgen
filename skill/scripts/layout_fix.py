#!/usr/bin/env python3
"""Relayout a chapter's quest grid from its dependency graph.

AutoQuestGen lays chapters out hub-and-spoke around whichever item most
quests depend on: dozens of long dependency lines fan out across the grid
and pass under unrelated quests. layout_check sees it (L9 crossings, L5
long edges) but nothing fixed it — a generated chapter shipped spaghetti
and a human rearranged it by hand in game.

This rewrites only `x`/`y`. The shape comes from the graph, which is a fact
about the progression rather than an authoring choice:

  tier    longest-path depth from the chapter's roots (dependencies define
          the order; a quest sits one tier after its deepest parent)
  column  the tier — progression reads left to right
  row     position within the tier, ordered by where the quest was before
          (y, then x, then file order) so a re-run moves as little as
          possible; the tier is centred on y like FUQ's derive_chapter

Every edge now spans 1–2 columns, so crossings drop to whatever
tier-skipping dependencies genuinely need. Edges, ids, rewards and text are
untouched. Chapters with `default_hide_dependency_lines: true` are skipped —
no lines are drawn, so geometry cannot mislead anyone (same rule as
layout_check L9/L10).

  python layout_fix.py <book_or_donor> [--chapter NAME ...] [--dry-run]
                        [--spacing 1.5]

Deterministic: same input bytes → same output bytes.
Exit 0 = written (or dry-run clean), 1 = nothing to do.
"""

from __future__ import annotations

import argparse
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import questenv  # noqa: E402
import snbtio  # noqa: E402

sys.path.insert(0, questenv.fuq_tools_dir())
from snbt import Num  # noqa: E402

EPS = 1e-6

__all__ = ["tiers_of", "relayout", "relayout_book"]


def _num(value) -> float:
    return float(getattr(value, "value", value))


def _parents_of(quests: list[dict], idset: set[str]) -> dict[str, list[str]]:
    parents: dict[str, list[str]] = {}
    for q in quests:
        qid = q.get("id")
        deps = q.get("dependencies")
        parents[qid] = (
            [str(d) for d in deps if isinstance(d, (str,)) and str(d) in idset]
            if isinstance(deps, list)
            else []
        )
    return parents


def tiers_of(quests: list[dict]) -> dict[str, int]:
    """Longest-path tier per quest id (cycle-safe: back edges count as 0)."""
    idset = {q.get("id") for q in quests if isinstance(q.get("id"), str)}
    parents = _parents_of(quests, idset)
    tier: dict[str, int] = {}
    in_progress: set[str] = set()

    def depth(qid: str) -> int:
        if qid in tier:
            return tier[qid]
        if qid in in_progress:  # cycle — the lint gate flags it; lay out flat
            return -1
        in_progress.add(qid)
        best = -1
        for p in parents.get(qid, ()):
            d = depth(p)
            if d > best:
                best = d
        in_progress.discard(qid)
        tier[qid] = best + 1
        return tier[qid]

    for q in quests:
        depth(q["id"])
    return tier


def relayout(chapter: dict, spacing: float = 1.5) -> tuple[int, int]:
    """Rewrite x/y in one parsed chapter. Returns (moved, tier count).

    Vertical spacing is fixed; the gap between two columns grows with the
    fan width of either tier. Without that, a hub's diagonal edges graze the
    sibling rows between them (layout_check L9: a line passing within the
    0.55-unit icon clearance of an unrelated node) — the geometry that makes
    hub-and-spoke chapters read as spaghetti.
    """
    quests = [q for q in chapter.get("quests", []) if isinstance(q, dict)]
    quests = [q for q in quests if isinstance(q.get("id"), str)]
    if not quests:
        return 0, 0

    tier = tiers_of(quests)

    # row order inside a tier: where the quest sits today (y, x, file order),
    # so a re-run shuffles as little as possible
    order = sorted(
        range(len(quests)),
        key=lambda i: (
            tier[quests[i]["id"]],
            _num(quests[i].get("y", Num(0, "d"))),
            _num(quests[i].get("x", Num(0, "d"))),
            i,
        ),
    )
    by_tier: dict[int, list[int]] = {}
    for i in order:
        by_tier.setdefault(tier[quests[i]["id"]], []).append(i)

    # barycenter sweeps: pull each quest toward its parents' (then children's)
    # row positions so dependency lines run mostly parallel instead of
    # fanning across the tier — the same layered-layout heuristic FUQ's
    # validator credits for RS/AE2 going from 19 crossings to 0
    idset = {q["id"] for q in quests}
    parents = _parents_of(quests, idset)
    children: dict[str, list[str]] = {}
    for qid, ps in parents.items():
        for p in ps:
            children.setdefault(p, []).append(qid)
    for sweep in range(4):
        downward = sweep % 2 == 0
        seq = sorted(by_tier)
        if not downward:
            seq.reverse()
        for t in seq:
            nbrs = parents if downward else children
            anchor_t = t - 1 if downward else t + 1
            if anchor_t not in by_tier and t not in by_tier:
                continue
            anchor_rows: dict[str, int] = {}
            if anchor_t in by_tier:
                for row, i in enumerate(by_tier[anchor_t]):
                    anchor_rows[quests[i]["id"]] = row
            keyed = {}
            for row, i in enumerate(by_tier[t]):
                qid = quests[i]["id"]
                anchors = [
                    anchor_rows[n] for n in nbrs.get(qid, ()) if n in anchor_rows
                ]
                keyed[i] = (
                    sum(anchors) / len(anchors) if anchors else float(row),
                    row,  # stable tiebreak: keep today's order
                )
            by_tier[t] = sorted(by_tier[t], key=lambda i: keyed[i])

    # column x positions: a tier starts where the previous one ended, plus a
    # gap wide enough that diagonal edges clear the sibling rows of both tiers
    col_x: dict[int, float] = {}
    x = 0.0
    tiers_sorted = sorted(by_tier)
    for pos, t in enumerate(tiers_sorted):
        col_x[t] = x
        if pos + 1 < len(tiers_sorted):
            nxt = tiers_sorted[pos + 1]
            fan = 0.35 * max(len(by_tier[t]) - 1, len(by_tier[nxt]) - 1)
            x += max(spacing, fan)

    moved = 0
    for t in tiers_sorted:
        rows = by_tier[t]
        offset = (len(rows) - 1) / 2
        for row, i in enumerate(rows):
            q = quests[i]
            nx = Num(col_x[t], "d")
            ny = Num((row - offset) * spacing, "d")
            old_x = q.get("x")
            old_y = q.get("y")
            if (
                old_x is not None
                and old_y is not None
                and abs(_num(old_x) - nx.value) < EPS
                and abs(_num(old_y) - ny.value) < EPS
                and getattr(old_x, "suffix", "") == "d"
            ):
                continue
            q["x"], q["y"] = nx, ny
            moved += 1
    return moved, len(by_tier)


def relayout_book(
    book: Path, only: list[str] | None = None, spacing: float = 1.5
) -> list[tuple[str, int, int]]:
    """Relayout every eligible chapter. Returns (name, moved, tiers) rows."""
    chapters_dir = book / "chapters"
    files = sorted(chapters_dir.glob("*.snbt")) if chapters_dir.is_dir() else []
    if not files:
        raise SystemExit(f"error: no chapters under {chapters_dir}")
    wanted = set(only or [])
    rows = []
    for path in files:
        if wanted and path.stem not in wanted:
            continue
        data, newline = snbtio.read_file(path)
        if data.get("default_hide_dependency_lines") is True:
            rows.append((path.stem, 0, 0))
            continue
        moved, tiers = relayout(data, spacing)
        if moved:
            snbtio.write_file(path, data, newline)
        rows.append((path.stem, moved, tiers))
    return rows


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description="Relayout chapters on the dep graph")
    ap.add_argument("book", help="book or donor dir (chapters/, lang/)")
    ap.add_argument("--chapter", nargs="*", help="only these chapter stems")
    ap.add_argument("--spacing", type=float, default=1.5, help="grid spacing")
    ap.add_argument(
        "--dry-run", action="store_true", help="report what would move, write nothing"
    )
    args = ap.parse_args(argv[1:])

    book = Path(args.book)
    chapters_dir = book / "chapters"
    files = sorted(chapters_dir.glob("*.snbt")) if chapters_dir.is_dir() else []
    if not files:
        ap.error(f"no chapters under {chapters_dir}")
    wanted = set(args.chapter or [])
    if wanted and (missing := wanted - {p.stem for p in files}):
        ap.error(f"no such chapter(s): {sorted(missing)}")

    rows = []
    for path in files:
        if wanted and path.stem not in wanted:
            continue
        data, newline = snbtio.read_file(path)
        if data.get("default_hide_dependency_lines") is True:
            print(f"{path.stem}: hidden dependency lines — skipped")
            rows.append((path.stem, 0, 0))
            continue
        moved, tiers = relayout(data, args.spacing)
        rows.append((path.stem, moved, tiers))
        if moved and not args.dry_run:
            snbtio.write_file(path, data, newline)
        print(
            f"{path.stem}: {moved} quest(s) moved across {tiers} tier(s)"
            + ("  (dry-run)" if args.dry_run else "")
        )
    return 0 if any(m for _n, m, _t in rows) or args.dry_run else 1


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
