#!/usr/bin/env python3
"""Merge generated chapters into an EXISTING FTB Quests book without touching it.

One command for the whole job: it can take a RAW AutoQuestGen donor book and
select, prune and restamp one chapter from it on the fly (in a temp dir under
the OS temp dir — no donor directory is left behind), or merge an already
prepared donor as before.

  - refuses to run while the target instance's client is running (the game
    re-saves the book on exit and would clobber the merge)
  - lints the donor first and refuses on hard findings
  - validates reward-table references and (optionally) item ids against the
    target pack BEFORE copying anything
  - copies selected chapters into `chapters/`, preserving the book's line
    endings (donor chapters are normalised to them)
  - appends donor groups to `chapter_groups.snbt` (an existing group with the
    same title is reused; `--group-id <existing>` merges into that group)
  - appends donor lang keys to `lang/en_us.snbt` (existing keys always win)
  - bumps `order_index` to avoid collisions inside the target group
  - **never touches `data.snbt`**
  - backs the book up to a sibling `<book>.pre-merge-<ts>/` (never inside the
    book, where stray `.snbt` files confuse reviews and lint runs)
  - lints afterwards and reports findings **relative to the target baseline**

All SNBT is read and written through `snbtio` (the vendored FUQ engine's
round-trip parser), so chapter trees are edited as data instead of by regex —
key order follows FTB's own canonical (alphabetical) serialisation, and a
book merged here survives its first in-game edit without a whole-file diff.

usage:
  python merge_book.py <existing_book_dir> <donor_book_dir> [options]

Raw AutoQuestGen donor (select + prune + restamp one chapter):
  --chapter NAME         donor chapter file stem or `filename:` value
  --title REGEX          pick the chapter whose lang title matches
                         (case-insensitive; the chapter with the most quests
                         wins when a mod name also appears elsewhere)
  --filename NAME        output chapter file stem (default <title>_progression)
  --chapter-title TXT    override the chapter title
  --group-title TXT      override the group title (default: upper-case title)
  --group-id HEX         force the group id; if the target book already has a
                         group with this id, the chapter joins it
  --seed TEXT            deterministic restamping (same seed + donor -> same ids)
  --keep-art             keep the decorative images block
  --keep-loot            keep table_id/choice rewards (they will not resolve)

Prepared donor (a previous prep/restamp output):
  --only NAME [NAME ...] merge these donor chapter file stems/names
  --all                  merge every donor chapter (default)

Common:
  --dry-run              print the plan, write nothing
  --force                proceed even if the target client looks live
  --validate-items DIR   mods dir (or minecraft/ dir) of the TARGET pack; fails
                         if a task/reward item does not exist there
"""

from __future__ import annotations

import argparse
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import ftb_ids  # noqa: E402
import fuqids  # noqa: E402
import layout_check  # noqa: E402
import manifest as manifest_mod  # noqa: E402
import missing_item_resolver  # noqa: E402
import questenv  # noqa: E402
import restamp_book  # noqa: E402
import snbt_lint  # noqa: E402
import snbtio  # noqa: E402

HEX16 = re.compile(r"^[0-9A-Fa-f]{16}$")
COLOR_CODE = re.compile(r"&[0-9a-z]")


# --- SNBT tree helpers (shared with restamp_book via fuqids) ---------------

from fuqids import hexids, remap_tree  # noqa: E402,F401  (re-exported)


def item_ids(value) -> set[str]:
    """Every `item: { id: ... }` payload id in the tree (tasks and rewards)."""
    found: set[str] = set()
    if isinstance(value, dict):
        item = value.get("item")
        if isinstance(item, dict) and isinstance(item.get("id"), str):
            found.add(item["id"])
        for v in value.values():
            found |= item_ids(v)
    elif isinstance(value, list):
        for v in value:
            found |= item_ids(v)
    return found


def reward_table_refs(value) -> list[int]:
    """Every reward `table_id` long in the tree."""
    found: list[int] = []
    if isinstance(value, dict):
        tid = value.get("table_id")
        if tid is not None:
            found.append(int(getattr(tid, "value", tid)))
        for v in value.values():
            found.extend(reward_table_refs(v))
    elif isinstance(value, list):
        for v in value:
            found.extend(reward_table_refs(v))
    return found


def load_snbt(path: Path) -> dict:
    """Parse an SNBT file, exiting with the file name on a parse error."""
    try:
        data, _nl = snbtio.read_file(path)
    except snbtio.SNBTError as exc:
        sys.exit(f"error: {path} is not parseable SNBT: {exc}")
    return data


def lang_titles(lang: dict) -> dict[str, str]:
    """group id -> plain title, from a parsed lang dict."""
    titles = {}
    for key, value in lang.items():
        m = re.match(r"^chapter_group\.([0-9A-Fa-f]{16})\.title$", key)
        if m and isinstance(value, str):
            titles[m.group(1)] = COLOR_CODE.sub("", value).strip()
    return titles


def chapter_titles(lang: dict, chapters: dict[str, Path]) -> dict[str, str]:
    """chapter file stem -> plain title, from a parsed lang dict."""
    out = {}
    for stem, data in chapters.items():
        cid = data.get("id")
        raw = lang.get(f"chapter.{cid}.title", "") if isinstance(cid, str) else ""
        out[stem] = COLOR_CODE.sub("", raw).strip() if isinstance(raw, str) else ""
    return out


# --- small text utilities ---------------------------------------------------


def table_long(hex_id: str) -> int:
    value = int(hex_id, 16)
    return value - 2**64 if value >= 2**63 else value


def read_text(path: Path) -> str:
    return path.read_bytes().decode("utf-8")


def book_newline(book: Path) -> str:
    """The line ending most of the book already uses.

    A book can arrive mixed (an older merge converted lang/ and
    chapter_groups.snbt to LF while the chapters stayed CRLF). Converging on
    the majority repairs those two files instead of widening the mix.
    """
    crlf = lf = 0
    paths = [
        *sorted((book / "chapters").glob("*.snbt")),
        book / "lang" / "en_us.snbt",
        book / "chapter_groups.snbt",
    ]
    for path in paths:
        if not path.exists():
            continue
        if b"\r\n" in path.read_bytes():
            crlf += 1
        else:
            lf += 1
    return "\r\n" if crlf >= lf else "\n"


def write_text(path: Path, text: str, newline: str) -> None:
    body = text.replace("\r\n", "\n").replace("\r", "\n")
    if newline != "\n":
        body = body.replace("\n", newline)
    if not body.endswith("\n"):
        body += "\n"  # FTB ends every .snbt file with a newline
    path.write_bytes(body.encode("utf-8"))


def collect_ids(data: dict) -> set[str]:
    """Every object id a chapter file owns: tree ids plus its filename."""
    ids = set(hexids(data))
    filename = data.get("filename")
    if isinstance(filename, str):
        ids.add(filename)
    return ids


def donor_chapters(donor: Path, only: list[str]) -> list[Path]:
    files = sorted((donor / "chapters").glob("*.snbt"))
    if not only:
        return files
    wanted = set(only)
    picked = []
    names: set[str] = set()
    for f in files:
        data = load_snbt(f)
        filename = data.get("filename")
        if f.stem in wanted or (isinstance(filename, str) and filename in wanted):
            picked.append(f)
            names.add(f.stem)
            if isinstance(filename, str):
                names.add(filename)
    missing = wanted - names
    if missing:
        print(f"WARN donor has no chapter(s): {sorted(missing)}", file=sys.stderr)
    return picked


def live_client(book: Path) -> list[str]:
    """Processes that look like a running client for this instance."""
    try:
        mc = book.parents[2]
    except IndexError:
        return []
    hits = []
    try:
        out = subprocess.run(
            ["pgrep", "-af", "java"], capture_output=True, text=True, timeout=5
        )
    except (FileNotFoundError, subprocess.SubprocessError):
        return []
    for line in out.stdout.splitlines():
        if str(mc) in line or str(mc.parent) in line:
            hits.append(line[:160])
    return hits


def norm_title(text: str) -> str:
    return re.sub(r"[^a-z0-9]+", "", text.lower())


def slug(text: str) -> str:
    return re.sub(r"[^a-z0-9]+", "_", text.strip().lower()).strip("_")


def quest_count(data: dict) -> int:
    quests = data.get("quests")
    return len(quests) if isinstance(quests, list) else 0


def select_chapter(book: Path, chapter: str | None, title: str | None) -> Path:
    """Resolve the donor chapter file from --chapter / --title / heuristics."""
    files = sorted((book / "chapters").glob("*.snbt"))
    if not files:
        sys.exit(f"error: no chapters under {book / 'chapters'}")

    lang_path = book / "lang" / "en_us.snbt"
    lang: dict = load_snbt(lang_path) if lang_path.exists() else {}
    titles = chapter_titles(lang, {p.stem: load_snbt(p) for p in files})

    if chapter:
        for path in files:
            data = load_snbt(path)
            filename = data.get("filename")
            if path.stem == chapter or (
                isinstance(filename, str) and filename == chapter
            ):
                return path
        # users think in mod names: accept an exact chapter title too
        wanted = chapter.strip().lower()
        titled = [p for p in files if titles[p.stem].strip().lower() == wanted]
        if len(titled) == 1:
            return titled[0]
        if len(titled) > 1:
            best = max(titled, key=lambda p: quest_count(load_snbt(p)))
            print(
                f"WARN {chapter!r} matches {len(titled)} chapter titles; picked "
                f"{best.stem} ({quest_count(load_snbt(best))} quests)",
                file=sys.stderr,
            )
            return best
        known = ", ".join(f"{p.stem}={titles[p.stem] or 'untitled'}" for p in files)
        sys.exit(
            f"error: no donor chapter named {chapter!r} (try --title <regex>; "
            f"available: {known})"
        )

    if title:
        rx = re.compile(title, re.I)
        matches = [p for p in files if rx.search(titles[p.stem])]
        if not matches:
            sys.exit(f"error: no donor chapter title matches {title!r}")
        # a mod name also appears in the titles of the onboarding arc; the
        # chapter with the most quests is the mod chapter
        best = max(matches, key=lambda p: quest_count(load_snbt(p)))
        if len(matches) > 1:
            print(
                f"WARN {title!r} matched {len(matches)} chapters; picked "
                f"{best.stem} ({titles[best.stem]}, "
                f"{quest_count(load_snbt(best))} quests) from "
                + ", ".join(f"{p.stem}={quest_count(load_snbt(p))}q" for p in matches),
                file=sys.stderr,
            )
        return best

    # heuristic: the biggest chapter that is not the shop / campaign wrapper
    candidates = [
        p for p in files if not p.stem.startswith(("shop_", "campaign_"))
    ] or files
    best = max(candidates, key=lambda p: quest_count(load_snbt(p)))
    print(
        f"WARN no --chapter/--title given; using {best.stem} "
        f"({titles[best.stem] or 'untitled'}, {quest_count(load_snbt(best))} quests) — "
        "pass --title to be explicit",
        file=sys.stderr,
    )
    return best


# --- donor prep: select, prune, strip, restamp -----------------------------


def prepare_donor(
    donor: Path,
    out_dir: Path,
    *,
    chapter: str | None,
    title: str | None,
    filename: str | None,
    chapter_title: str | None,
    group_title: str | None,
    group_id: str | None,
    seed: str | None,
    module: int | None = None,
    keep_art: bool,
    keep_loot: bool,
) -> tuple[Path, dict]:
    """Select + prune + restamp ONE chapter from a raw AutoQuestGen donor.

    Writes a mini donor book (chapters/, chapter_groups.snbt, lang/en_us.snbt)
    to `out_dir` and returns (dir, provenance). Provenance is printed by the
    caller, never written to disk.
    """
    chapter_path = select_chapter(donor, chapter, title)
    data = load_snbt(chapter_path)

    old_chapter = data.get("id")
    if not isinstance(old_chapter, str) or not HEX16.match(old_chapter):
        sys.exit(f"error: {chapter_path.name} has no chapter `id:` field")

    donor_lang_path = donor / "lang" / "en_us.snbt"
    donor_lang: dict = load_snbt(donor_lang_path) if donor_lang_path.exists() else {}
    raw_title = donor_lang.get(f"chapter.{old_chapter}.title", chapter_path.stem)
    ch_title = COLOR_CODE.sub("", str(raw_title)).strip()
    newname = filename or f"{slug(ch_title)}_progression"
    g_title = group_title or ch_title.upper()

    counts = {
        "images_stripped": 0,
        "loot_rewards_removed": 0,
        "external_deps_dropped": 0,
        "external_links_dropped": 0,
        "lang_keys_dropped": 0,
    }

    if not keep_art and data.pop("images", None) is not None:
        counts["images_stripped"] = 1
    if not keep_loot:
        for quest in data.get("quests", []):
            if not isinstance(quest, dict):
                continue
            rewards = quest.get("rewards")
            if not isinstance(rewards, list):
                continue
            kept = [
                r
                for r in rewards
                if not (
                    isinstance(r, dict)
                    and (
                        r.get("table_id") is not None
                        or r.get("type") in ("loot", "choice")
                    )
                )
            ]
            if len(kept) != len(rewards):
                counts["loot_rewards_removed"] += len(rewards) - len(kept)
                quest["rewards"] = kept

    own_old = {old_chapter} | {
        q.get("id")
        for q in data.get("quests", [])
        if isinstance(q, dict) and isinstance(q.get("id"), str)
    }

    for quest in data.get("quests", []):
        if not isinstance(quest, dict):
            continue
        deps = quest.get("dependencies")
        if isinstance(deps, list):
            keep = [d for d in deps if d in own_old]
            counts["external_deps_dropped"] += len(deps) - len(keep)
            if keep:
                quest["dependencies"] = keep
            else:
                # a quest with no dependencies simply omits the field
                quest.pop("dependencies", None)
    links = data.get("quest_links")
    if isinstance(links, list):
        keep = [l for l in links if l in own_old]
        counts["external_links_dropped"] += len(links) - len(keep)
        data["quest_links"] = keep if keep else []

    # deterministic restamp: computed ids (fuqids) or key + old id
    old_group = data.get("group") if isinstance(data.get("group"), str) else None
    if module is not None:
        if seed:
            print(
                "WARN --seed is ignored with --module (ids are computed from "
                "module + slot, not minted)",
                file=sys.stderr,
            )
        remap = fuqids.chapter_remap(data, module)
    else:
        key = seed or ""
        remap = restamp_book.build_remap(hexids(data), key)
    remap_tree(data, remap)
    chapter_id = remap[old_chapter]
    own_new = {remap[i] for i in own_old if i in remap} | {chapter_id}

    # host-owned fields
    data["filename"] = newname
    if group_id:
        gid = group_id
        if not ftb_ids.is_loadable(gid):
            sys.exit(
                f"error: --group-id {gid} is not a loadable id "
                "(16 uppercase hex, < 2^63 — see ftb_ids.py)"
            )
    elif module is not None:
        # the group id comes from the same computed scheme (fuqids.chapter_remap)
        gid = remap.get(old_group) if old_group else None
        if not gid:
            gid = fuqids.group_id(module)
    else:
        gid = ftb_ids.new_id(seed=f"{key}:group" if key else None)
    data["group"] = gid

    # lang: keep and re-key only the keys that belong to this chapter
    lang_out: dict[str, str] = {}
    total_donor_keys = sum(
        1 for k in donor_lang if k.startswith(("chapter.", "quest."))
    )
    for key_name, value in donor_lang.items():
        cm = re.match(r"^chapter\.([0-9A-Fa-f]{16})\.(.+)$", key_name)
        qm = re.match(r"^quest\.([0-9A-Fa-f]{16})\.(.+)$", key_name)
        if cm and cm.group(1) == old_chapter:
            if not isinstance(value, str):
                continue
            # the title is appended fresh below (clean of colour codes)
            if cm.group(2) == "title":
                continue
            lang_out[f"chapter.{chapter_id}.{cm.group(2)}"] = value
        elif qm and remap.get(qm.group(1)) in (own_new - {chapter_id}):
            if not isinstance(value, str):
                continue
            lang_out[f"quest.{remap[qm.group(1)]}.{qm.group(2)}"] = value
    kept_lines = len(lang_out)
    counts["lang_keys_dropped"] = max(0, total_donor_keys - kept_lines)
    lang_out[f"chapter.{chapter_id}.title"] = ch_title
    lang_out[f"chapter_group.{gid}.title"] = g_title

    quests = quest_count(data)
    summary = (
        f"{newname}: chapter={chapter_id} group={gid} quests={quests} "
        f"lang_keys={len(lang_out)} " + " ".join(f"{k}={v}" for k, v in counts.items())
    )
    if module is not None:
        summary += f" module=0x{module:02x} (computed ids)"

    # self-check before writing: these are the merge-killers
    text = snbtio.dumps(data)
    lang_text = snbtio.dumps(lang_out)
    problems = []
    if ftb_ids.find_unloadable(text):
        problems.append("unloadable id in chapter")
    if ftb_ids.find_unloadable(lang_text):
        problems.append("unloadable id in lang")
    if re.search(r"__R\d+__", text):
        problems.append("templating residue")
    if not keep_loot and "table_id:" in text:
        problems.append("table_id survived")
    if problems:
        sys.exit(f"error: {newname}: " + "; ".join(problems))

    (out_dir / "chapters").mkdir(parents=True, exist_ok=True)
    (out_dir / "lang").mkdir(parents=True, exist_ok=True)
    write_text(out_dir / "chapters" / f"{newname}.snbt", text, "\n")
    write_text(
        out_dir / "chapter_groups.snbt",
        snbtio.dumps({"chapter_groups": [{"id": gid}]}),
        "\n",
    )
    write_text(out_dir / "lang" / "en_us.snbt", lang_text, "\n")

    provenance = {
        "source_book": str(donor),
        "chapter_file": chapter_path.name,
        "chapter_id_old": old_chapter,
        "chapter_id": chapter_id,
        "group_id": gid,
        "title": ch_title,
        "filename": newname,
        "quests": quests,
        "lang_keys": len(lang_out),
        "seed": seed,
        **({"module": f"0x{module:02x}"} if module is not None else {}),
        **counts,
    }
    print(summary)
    return out_dir, provenance


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description="Merge donor chapters into a book")
    ap.add_argument(
        "existing", help="existing book dir (chapters/, lang/, chapter_groups.snbt)"
    )
    ap.add_argument("donor", help="donor book dir (raw AutoQuestGen or prepared)")
    ap.add_argument(
        "--all", action="store_true", help="merge every donor chapter (default)"
    )
    ap.add_argument(
        "--only", nargs="+", help="merge only these donor chapter stems/names"
    )
    ap.add_argument(
        "--chapter", help="raw donor: chapter file stem or filename to select"
    )
    ap.add_argument("--title", help="raw donor: regex against the donor chapter title")
    ap.add_argument("--filename", help="raw donor: output chapter file stem")
    ap.add_argument("--chapter-title", dest="chapter_title")
    ap.add_argument("--group-title", dest="group_title")
    ap.add_argument(
        "--group-id",
        help="raw donor: force the group id (joins an existing group with it)",
    )
    ap.add_argument("--seed", help="raw donor: deterministic restamping seed")
    ap.add_argument(
        "--module",
        help=(
            "raw donor: compute every id on the FUQ scheme for this module "
            "number (0-255, e.g. 0x70) instead of seeding random ids"
        ),
    )
    ap.add_argument("--keep-art", action="store_true")
    ap.add_argument("--keep-loot", action="store_true")
    ap.add_argument(
        "--items-manifest",
        metavar="FILE",
        help="item manifest for --validate-items (built by manifest.py build); "
        "default: QUESTGEN_ITEMS_MANIFEST env, else a live jar scan",
    )
    ap.add_argument(
        "--dry-run", action="store_true", help="print the plan, write nothing"
    )
    ap.add_argument(
        "--force", action="store_true", help="ignore a running target client"
    )
    ap.add_argument(
        "--validate-items",
        metavar="DIR",
        help="target pack mods dir (or minecraft/ dir) to validate item ids against",
    )
    args = ap.parse_args(argv[1:])

    book, donor = Path(args.existing), Path(args.donor)
    for label, path in (("existing", book), ("donor", donor)):
        if not (path / "chapters").is_dir():
            print(f"error: {label} book has no chapters/ dir: {path}", file=sys.stderr)
            return 2

    raw = bool(args.chapter or args.title or args.module)
    temp_dir: Path | None = None
    try:
        if raw:
            if args.only:
                print(
                    "error: --only applies to prepared donors; use --chapter/--title "
                    "for a raw AutoQuestGen donor",
                    file=sys.stderr,
                )
                return 2
            temp_dir = Path(tempfile.mkdtemp(prefix="questgen-merge-"))
            module: int | None = None
            if args.module:
                try:
                    module = fuqids.parse_module(args.module)
                except ValueError as exc:
                    print(f"error: --module {args.module}: {exc}", file=sys.stderr)
                    return 2
                if module not in fuqids.RESERVED_BLOCK:
                    print(
                        f"WARN --module 0x{module:02x} is outside the reserved "
                        "block for generated content (0x70–0x7F); ids may "
                        "collide with FUQ library modules",
                        file=sys.stderr,
                    )
            donor_dir, provenance = prepare_donor(
                donor,
                temp_dir,
                chapter=args.chapter,
                title=args.title,
                filename=args.filename,
                chapter_title=args.chapter_title,
                group_title=args.group_title,
                group_id=args.group_id,
                seed=args.seed,
                module=module,
                keep_art=args.keep_art,
                keep_loot=args.keep_loot,
            )
            print("provenance:")
            for key in sorted(provenance):
                print(f"  {key}: {provenance[key]}")
        else:
            if any(
                (
                    args.filename,
                    args.chapter_title,
                    args.group_title,
                    args.group_id,
                    args.keep_art,
                    args.keep_loot,
                )
            ):
                print(
                    "error: --filename/--chapter-title/--group-title/--group-id/"
                    "--keep-art/--keep-loot apply to a raw donor (pass --chapter or "
                    "--title)",
                    file=sys.stderr,
                )
                return 2
            donor_dir = donor

        code = run_merge(book, donor_dir, args)
    finally:
        if temp_dir is not None:
            shutil.rmtree(temp_dir, ignore_errors=True)
    return code


def run_merge(book: Path, donor: Path, args) -> int:
    """The merge itself, against a prepared donor dir."""
    only = args.only or []

    chapters = donor_chapters(donor, only)
    if not chapters:
        print("error: nothing to merge", file=sys.stderr)
        return 2

    # --- guard: the game rewrites the book on exit -------------------------
    if not args.force and os.environ.get("QUESTGEN_SKIP_LIVE_CHECK") != "1":
        live = live_client(book)
        if live:
            print(
                "error: a client for this instance is running — stop it first "
                "(it re-saves the book on exit and would clobber the merge). "
                "Pass --force to override.\n  " + "\n  ".join(live),
                file=sys.stderr,
            )
            return 3

    # --- baseline, for a meaningful delta after the write -----------------
    base_findings = snbt_lint.lint(book)
    base_hard = len([f for f in base_findings if not f.startswith("WARN ")])
    base_warn = len([f for f in base_findings if f.startswith("WARN ")])

    # --- donor gate: never merge a book that is already broken -------------
    donor_findings = snbt_lint.lint(donor)
    donor_hard = [f for f in donor_findings if not f.startswith("WARN ")]
    if donor_hard:
        print(
            "error: donor has hard lint findings — fix or re-prep it:",
            file=sys.stderr,
        )
        for f in donor_hard[:10]:
            print(f"  {f}", file=sys.stderr)
        return 1

    # --- donor layout gate: geometry is cheaper to fix before the merge ----
    layout_findings = layout_check.findings(donor)
    layout_hard = [f for f in layout_findings if not f.startswith("WARN ")]
    if layout_hard:
        print(
            "error: donor has hard layout findings (layout_check.py has details):",
            file=sys.stderr,
        )
        for f in layout_hard[:10]:
            print(f"  {f}", file=sys.stderr)
        return 1
    layout_warn = len(layout_findings) - len(layout_hard)

    selected: list[tuple[Path, dict]] = [(f, load_snbt(f)) for f in chapters]
    selected_ids: set[str] = set()
    for _path, data in selected:
        selected_ids |= collect_ids(data)

    # --- target collision (selected chapters only) -------------------------
    target_files = sorted((book / "chapters").glob("*.snbt"))
    target: list[tuple[Path, dict]] = [(p, load_snbt(p)) for p in target_files]
    collision = selected_ids & {i for _p, data in target for i in collect_ids(data)}
    if collision:
        print(
            f"error: id collision with the existing book: {sorted(collision)[:6]} "
            "(re-merge with a different --seed)",
            file=sys.stderr,
        )
        return 1

    # --- reward tables: a merge never copies them --------------------------
    target_tables: dict[int, str] = {}
    for tf in sorted((book / "reward_tables").glob("*.snbt")):
        data = load_snbt(tf)
        tid = data.get("id")
        if isinstance(tid, str) and HEX16.match(tid):
            target_tables[table_long(tid)] = tf.stem
    dangling = []
    for path, data in selected:
        for tid in reward_table_refs(data):
            if tid not in target_tables:
                dangling.append((path.name, tid))
    if dangling:
        print(
            "error: chapters reference reward tables the target book does not have "
            "(a merge never copies data.snbt/reward_tables):",
            file=sys.stderr,
        )
        for name, tid in dangling[:10]:
            print(f"  {name}: table_id {tid}", file=sys.stderr)
        print(
            "  → strip those rewards (merge without --keep-loot) or copy the tables",
            file=sys.stderr,
        )
        return 1

    # --- item validation against the target pack (cross-pack merges) -------
    if args.validate_items:
        mods = Path(args.validate_items)
        if (mods / "mods").is_dir():
            mods = mods / "mods"
        if args.items_manifest:
            existing_items = manifest_mod.load(Path(args.items_manifest))
            source = f"manifest:{args.items_manifest}"
        else:
            existing_items, source = manifest_mod.known_ids(mods)
        print(f"item validation source: {source}")
        missing = sorted(
            {
                i
                for _path, data in selected
                for i in item_ids(data)
                if ":" in i and i not in existing_items
            }
        )
        if missing:
            print(
                f"error: {len(missing)} item id(s) do not exist in {mods} — this donor "
                "was scanned from a different pack:",
                file=sys.stderr,
            )
            for i in missing[:12]:
                print(f"  {i}", file=sys.stderr)
            return 1

    # --- groups: reuse by title, otherwise add ----------------------------
    groups_path = book / "chapter_groups.snbt"
    host_groups_data: dict = load_snbt(groups_path) if groups_path.exists() else {}
    host_groups: set[str] = {
        g.get("id")
        for g in host_groups_data.get("chapter_groups", [])
        if isinstance(g, dict) and isinstance(g.get("id"), str)
    }
    lang_path = book / "lang" / "en_us.snbt"
    host_lang: dict = load_snbt(lang_path) if lang_path.exists() else {}
    donor_lang_path = donor / "lang" / "en_us.snbt"
    donor_lang: dict = load_snbt(donor_lang_path) if donor_lang_path.exists() else {}
    host_titles = {norm_title(t): gid for gid, t in lang_titles(host_lang).items()}
    donor_titles = lang_titles(donor_lang)

    group_map: dict[str, str] = {}
    groups_to_add: list[str] = []
    for _path, data in selected:
        gid = data.get("group")
        if not isinstance(gid, str):
            continue
        if gid in group_map:
            continue
        title = donor_titles.get(gid, "")
        reused = host_titles.get(norm_title(title)) if title else None
        if reused:
            group_map[gid] = reused
            print(f"note: reusing existing group {reused} ({title})")
        elif gid in host_groups:
            group_map[gid] = gid
        else:
            group_map[gid] = gid
            groups_to_add.append(gid)

    # --- order_index: avoid collisions inside the target group ------------
    order_by_group: dict[str, int] = {}
    for _path, data in target:
        gid = data.get("group")
        order = data.get("order_index")
        if isinstance(gid, str) and isinstance(order, int):
            order_by_group[gid] = max(order_by_group.get(gid, 0), order)

    # --- transform chapter trees -------------------------------------------
    rewritten: list[tuple[Path, dict, str]] = []
    for path, data in selected:
        gid = data.get("group")
        gid = gid if isinstance(gid, str) else "0000000000000000"
        final_gid = group_map.get(gid, gid)
        if data.get("group") is not None:
            data["group"] = final_gid
        wanted = (
            data.get("order_index") if isinstance(data.get("order_index"), int) else 0
        )
        ceiling = order_by_group.get(final_gid, 0)
        if wanted <= ceiling:
            wanted = ceiling + 1
        order_by_group[final_gid] = wanted
        data["order_index"] = wanted
        rewritten.append((path, data, final_gid))

    # --- plan --------------------------------------------------------------
    print(f"merge {len(rewritten)} chapter(s) into {book}")
    for path, _data, gid in rewritten:
        print(f"  + {path.stem} → group {gid}")
    if groups_to_add:
        print(f"  groups to add: {len(groups_to_add)}")
    if args.dry_run:
        print("  dry-run: nothing written")
        return 0

    # --- backup OUTSIDE the book dir --------------------------------------
    # Two merges within the same second must not collide: add -2, -3, …
    stamp = questenv.now_stamp()
    backup = book.with_name(f"{book.name}.pre-merge-{stamp}")
    suffix = 1
    while backup.exists():
        suffix += 1
        backup = book.with_name(f"{book.name}.pre-merge-{stamp}-{suffix}")
    backup.mkdir(parents=True)
    for name in ("chapter_groups.snbt", "lang/en_us.snbt"):
        src = book / name
        if src.exists():
            dest = backup / name
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(src, dest)
    for path, _data, _gid in rewritten:
        shutil.copy2(path, backup / path.name)
    print(f"  backup: {backup}")

    # --- copy chapters, normalised to the book's line endings -------------
    target_nl = book_newline(book)
    for path, data, _gid in rewritten:
        write_text(book / "chapters" / path.name, snbtio.dumps(data), target_nl)

    # --- groups ------------------------------------------------------------
    added_groups: list[str] = []
    if groups_to_add:
        if not host_groups_data:
            host_groups_data = {"chapter_groups": []}
        entries = host_groups_data.get("chapter_groups")
        if not isinstance(entries, list):
            print(
                "error: chapter_groups.snbt has no chapter_groups list",
                file=sys.stderr,
            )
            return 1
        entries.extend({"id": g} for g in groups_to_add)
        write_text(groups_path, snbtio.dumps(host_groups_data), target_nl)
        added_groups = list(groups_to_add)

    # --- lang --------------------------------------------------------------
    added_keys = skipped = 0
    if donor_lang and lang_path.exists():
        # keep group titles only for groups we actually added/reused
        kept_groups = {group_map.get(g, g) for g in group_map} | set(added_groups)
        host = load_snbt(lang_path)
        for key, value in donor_lang.items():
            gm = re.match(r"^chapter_group\.([0-9A-Fa-f]{16})\.title$", key)
            if gm and gm.group(1) not in kept_groups:
                continue
            if key in host:
                skipped += 1
                continue
            host[key] = value
            added_keys += 1
        write_text(lang_path, snbtio.dumps(host), target_nl)

    # --- verify the group wiring actually landed --------------------------
    final_groups: set[str] = set()
    if groups_path.exists():
        final = load_snbt(groups_path)
        final_groups = {
            g.get("id")
            for g in final.get("chapter_groups", [])
            if isinstance(g, dict) and isinstance(g.get("id"), str)
        }
    missing_groups = {
        final_gid
        for _p, _data, final_gid in rewritten
        if final_gid not in final_groups and final_gid != "0000000000000000"
    }
    if missing_groups:
        print(
            f"error: chapter group(s) still missing after merge: {sorted(missing_groups)}",
            file=sys.stderr,
        )
        return 1

    # --- lint delta --------------------------------------------------------
    findings = snbt_lint.lint(book)
    hard = [f for f in findings if not f.startswith("WARN ")]
    warn = len(findings) - len(hard)
    print(
        f"  groups added: {len(added_groups)}  lang keys added: {added_keys}"
        f"  (existing keys kept: {skipped})"
    )
    print(
        f"  lint: {len(hard)} hard finding(s) ({len(hard) - base_hard:+d} vs baseline), "
        f"{warn} warning(s) ({warn - base_warn:+d}); "
        f"layout: {layout_warn} warning(s)"
    )
    for f in hard[:10]:
        print(f"  HARD {f}")
    return 1 if hard else 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
