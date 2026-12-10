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
  - appends donor groups to `chapter_groups.snbt` (one-line and multi-line
    block formats both parse; an existing group with the same title is reused;
    `--group-id <existing>` merges into that existing group)
  - appends donor lang keys to `lang/en_us.snbt` (existing keys always win)
  - bumps `order_index` to avoid collisions inside the target group
  - **never touches `data.snbt`**
  - backs the book up to a sibling `<book>.pre-merge-<ts>/` (never inside the
    book, where stray `.snbt` files confuse reviews and lint runs)
  - lints afterwards and reports findings **relative to the target baseline**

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
import layout_check  # noqa: E402
import missing_item_resolver  # noqa: E402
import questenv  # noqa: E402
import restamp_book  # noqa: E402
import snbt_lint  # noqa: E402

GROUPS_LIST = re.compile(r"(chapter_groups:\s*\[)(.*?)(\n\t\])", re.S)
GROUP_ID_ANY = re.compile(r'id:\s*"([0-9A-F]{16})"')
GROUP_REF = re.compile(r'^(\tgroup:\s*)"([0-9A-F]{16})"', re.M)
ORDER_FIELD = re.compile(r"^(\torder_index:\s*)(\d+)", re.M)
FILENAME_FIELD = re.compile(r'^\tfilename:\s*"([^"]+)"', re.M)
LANG_KEY = re.compile(r"^\s*([A-Za-z0-9_.]+):", re.M)
LANG_LINE = re.compile(r"^\t([A-Za-z0-9_.]+):\s*(.*)$")
TABLE_ID = re.compile(r"^\s*table_id:\s*(\d+)L", re.M)
ITEM_REF = re.compile(r'\bitem:\s*(?:\{\s*)?id:\s*"([^"]+)"')

# --- donor prep (select / prune / strip) ----------------------------------
CHAPTER_ID = re.compile(r'^\tid:\s*"([0-9A-F]{16})"', re.M)
IMAGES_EMPTY = re.compile(r"^\timages:\s*\[\s*\]\n", re.M)
IMAGES_BLOCK = re.compile(r"^\timages:\s*\[\n.*?^\t\]\n", re.M | re.S)
QUEST_IDS = re.compile(r'^\t\t\tid:\s*"([0-9A-F]{16})"', re.M)
DEPS_LINE = re.compile(r"^(\t\t\tdependencies:\s*\[)([^\]]*)\]", re.M)
LINKS_LINE = re.compile(r"^(\tquest_links:\s*\[)([^\]]*)\]", re.M)
QUEST_BLOCK = re.compile(r"^\t\t\{\n(.*?)^\t\t\}", re.M | re.S)
REWARDS_AT = re.compile(r"rewards:\s*\[")
QUOTED_ID = re.compile(r'"([0-9A-Fa-f]{16})"')


def table_long(hex_id: str) -> int:
    value = int(hex_id, 16)
    return value - 2**64 if value >= 2**63 else value


def read_text(path: Path) -> str:
    return path.read_bytes().decode("utf-8")


def dominant_newline(text: str) -> str:
    return "\r\n" if "\r\n" in text else "\n"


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
    path.write_bytes(body.encode("utf-8"))


def group_ids(text: str) -> set[str]:
    m = GROUPS_LIST.search(text)
    return set(GROUP_ID_ANY.findall(m.group(2))) if m else set()


def collect_ids(texts: list[str]) -> set[str]:
    ids: set[str] = set()
    for text in texts:
        ids.update(
            m.group(2)
            for m in snbt_lint.ID_LINE.finditer(text)
            if snbt_lint.looks_like_object_id(m.group(2))
        )
        fm = FILENAME_FIELD.search(text)
        if fm:
            ids.add(fm.group(1))
    return ids


def donor_chapters(donor: Path, only: list[str]) -> list[Path]:
    files = sorted((donor / "chapters").glob("*.snbt"))
    if not only:
        return files
    wanted = set(only)
    picked = []
    for f in files:
        text = read_text(f)
        fm = FILENAME_FIELD.search(text)
        if f.stem in wanted or (fm and fm.group(1) in wanted):
            picked.append(f)
    missing = (
        wanted
        - {f.stem for f in picked}
        - {
            FILENAME_FIELD.search(read_text(f)).group(1)
            for f in picked
            if FILENAME_FIELD.search(read_text(f))
        }
    )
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


def group_titles(lang_text: str) -> dict[str, str]:
    return {
        m.group(1): re.sub(r"&[0-9a-z]", "", m.group(2)).strip()
        for m in re.finditer(
            r'chapter_group\.([0-9A-F]{16})\.title:\s*"([^"]*)"', lang_text
        )
    }


def norm_title(text: str) -> str:
    return re.sub(r"[^a-z0-9]+", "", text.lower())


def merge_lang(existing_text: str, donor_text: str) -> tuple[str, int, int]:
    existing_keys = set(LANG_KEY.findall(existing_text))
    add, skipped = [], 0
    for line in donor_text.splitlines():
        m = LANG_LINE.match(line)
        if not m:
            continue
        if m.group(1) in existing_keys:
            skipped += 1
            continue
        add.append("\t" + line.strip().rstrip(","))
    if add:
        existing_text = (
            existing_text.rstrip().removesuffix("}") + ",\n" + ",\n".join(add) + "\n}\n"
        )
    return existing_text, len(add), skipped


# --- donor prep: select, prune, strip, restamp -----------------------------


def chapter_title_of(path: Path, lang: str) -> str:
    text = path.read_text(encoding="utf-8", errors="replace")
    m = CHAPTER_ID.search(text)
    if not m:
        return ""
    t = re.search(rf'chapter\.{m.group(1)}\.title:\s*"([^"]*)"', lang)
    return re.sub(r"&[0-9a-z]", "", t.group(1)).strip() if t else ""


def quest_count(path: Path) -> int:
    return len(QUEST_BLOCK.findall(path.read_text(encoding="utf-8", errors="replace")))


def select_chapter(book: Path, chapter: str | None, title: str | None) -> Path:
    """Resolve the donor chapter file from --chapter / --title / heuristics."""
    files = sorted((book / "chapters").glob("*.snbt"))
    if not files:
        sys.exit(f"error: no chapters under {book / 'chapters'}")

    lang_path = book / "lang" / "en_us.snbt"
    lang = (
        lang_path.read_text(encoding="utf-8", errors="replace")
        if lang_path.exists()
        else ""
    )

    if chapter:
        for path in files:
            text = path.read_text(encoding="utf-8", errors="replace")
            fm = FILENAME_FIELD.search(text)
            if path.stem == chapter or (fm and fm.group(1) == chapter):
                return path
        # users think in mod names: accept an exact chapter title too
        wanted = chapter.strip().lower()
        titled = [
            p for p in files if chapter_title_of(p, lang).strip().lower() == wanted
        ]
        if len(titled) == 1:
            return titled[0]
        if len(titled) > 1:
            best = max(titled, key=quest_count)
            print(
                f"WARN {chapter!r} matches {len(titled)} chapter titles; picked "
                f"{best.stem} ({quest_count(best)} quests)",
                file=sys.stderr,
            )
            return best
        known = ", ".join(
            f"{p.stem}={chapter_title_of(p, lang) or 'untitled'}" for p in files
        )
        sys.exit(
            f"error: no donor chapter named {chapter!r} (try --title <regex>; "
            f"available: {known})"
        )

    if title:
        rx = re.compile(title, re.I)
        matches = [p for p in files if rx.search(chapter_title_of(p, lang))]
        if not matches:
            sys.exit(f"error: no donor chapter title matches {title!r}")
        # a mod name also appears in the titles of the onboarding arc; the
        # chapter with the most quests is the mod chapter
        best = max(matches, key=quest_count)
        if len(matches) > 1:
            print(
                f"WARN {title!r} matched {len(matches)} chapters; picked "
                f"{best.stem} ({chapter_title_of(best, lang)}, "
                f"{quest_count(best)} quests) from "
                + ", ".join(f"{p.stem}={quest_count(p)}q" for p in matches),
                file=sys.stderr,
            )
        return best

    # heuristic: the biggest chapter that is not the shop / campaign wrapper
    candidates = [
        p for p in files if not p.stem.startswith(("shop_", "campaign_"))
    ] or files
    best = max(candidates, key=quest_count)
    print(
        f"WARN no --chapter/--title given; using {best.stem} "
        f"({chapter_title_of(best, lang) or 'untitled'}, {quest_count(best)} quests) — "
        "pass --title to be explicit",
        file=sys.stderr,
    )
    return best


def strip_images(text: str) -> tuple[str, int]:
    text, n = IMAGES_BLOCK.subn("", text)
    if n:
        return text, n
    text, n = IMAGES_EMPTY.subn("", text)
    return text, 1 if n else 0


def _array_end(text: str, start: int) -> int:
    """Index of the `]` matching the `[` at `start` (-1 if unbalanced)."""
    depth = 0
    for i in range(start, len(text)):
        if text[i] == "[":
            depth += 1
        elif text[i] == "]":
            depth -= 1
            if depth == 0:
                return i
    return -1


def _objects(inner: str) -> list[tuple[int, int]]:
    """(start, end) of every top-level `{...}` chunk inside an array body."""
    spans, depth, start = [], 0, None
    for i, ch in enumerate(inner):
        if ch == "{":
            if depth == 0:
                start = i
            depth += 1
        elif ch == "}" and depth:
            depth -= 1
            if depth == 0 and start is not None:
                spans.append((start, i + 1))
    return spans


def strip_loot_rewards(text: str) -> tuple[str, int]:
    """Remove reward objects that reference a donor reward table.

    Works on both layouts AutoQuestGen emits: `rewards: [\n{...}\n]` and
    `rewards: [{...}]`. Layout, indentation and the surrounding text of the
    kept rewards are preserved byte for byte.
    """
    unmergeable = ("table_id:", 'type: "loot"', 'type: "choice"')
    out, pos, removed = [], 0, 0
    for m in REWARDS_AT.finditer(text):
        open_idx = m.end() - 1
        if open_idx < pos:
            continue
        close = _array_end(text, open_idx)
        if close < 0:
            continue
        inner = text[open_idx + 1 : close]
        spans = _objects(inner)
        if not spans:
            continue
        flags = [not any(k in inner[a:b] for k in unmergeable) for a, b in spans]
        if all(flags):
            continue
        segments, prev = [], 0
        for (a, b), keep in zip(spans, flags):
            segments.append(inner[prev:a])
            segments.append(inner[a:b] if keep else "")
            prev = b
        segments.append(inner[prev:])
        out.append(text[pos : open_idx + 1])
        out.append("".join(segments))
        pos = close
        removed += flags.count(False)
    out.append(text[pos:])
    return "".join(out), removed


def prune_refs(text: str, own: set[str], mode: str) -> tuple[str, int, int]:
    """Drop dependency/link ids that do not belong to this chapter."""
    dropped = empties = 0
    rx = DEPS_LINE if mode == "deps" else LINKS_LINE
    empty_form = "quest_links: [ ]" if mode == "links" else ""
    out, pos = [], 0
    for m in rx.finditer(text):
        ids = QUOTED_ID.findall(m.group(2))
        keep = [i for i in ids if i in own]
        dropped += len(ids) - len(keep)
        out.append(text[pos : m.start()])
        if keep:
            out.append(m.group(1) + " ".join(f'"{i}"' for i in keep) + "]")
        else:
            empties += 1
            if mode == "links":
                out.append(empty_form)
            # a quest with no dependencies simply omits the field
        pos = m.end()
    out.append(text[pos:])
    return "".join(out), dropped, empties


def slug(text: str) -> str:
    return re.sub(r"[^a-z0-9]+", "_", text.strip().lower()).strip("_")


def remap_chapter_lang(
    lang_text: str, old_chapter: str, remap: dict[str, str], own: set[str]
) -> list[str]:
    """Keep and re-key only the lang lines that belong to this chapter."""
    out = []
    for line in lang_text.splitlines():
        m = LANG_LINE.match(line)
        if not m:
            continue
        key, value = m.group(1), m.group(2)
        cm = re.match(r"chapter\.([0-9A-Fa-f]{16})\.(.+)", key)
        qm = re.match(r"quest\.([0-9A-Fa-f]{16})\.(.+)", key)
        if cm and cm.group(1) == old_chapter:
            out.append(f"\tchapter.{remap[old_chapter]}.{cm.group(2)}: {value}")
        elif qm and remap.get(qm.group(1)) in own:
            out.append(f"\tquest.{remap[qm.group(1)]}.{qm.group(2)}: {value}")
    return out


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
    keep_art: bool,
    keep_loot: bool,
) -> tuple[Path, dict]:
    """Select + prune + restamp ONE chapter from a raw AutoQuestGen donor.

    Writes a mini donor book (chapters/, chapter_groups.snbt, lang/en_us.snbt)
    to `out_dir` and returns (dir, provenance). Provenance is printed by the
    caller, never written to disk.
    """
    chapter_path = select_chapter(donor, chapter, title)
    text = chapter_path.read_text(encoding="utf-8", errors="replace")
    text = text.replace("\r\n", "\n").replace("\r", "\n")

    m = CHAPTER_ID.search(text)
    if not m:
        sys.exit(f"error: {chapter_path.name} has no chapter `id:` field")
    old_chapter = m.group(1)

    donor_lang_path = donor / "lang" / "en_us.snbt"
    donor_lang = (
        donor_lang_path.read_text(encoding="utf-8", errors="replace")
        if donor_lang_path.exists()
        else ""
    )
    tm = re.search(rf'chapter\.{old_chapter}\.title:\s*"([^"]*)"', donor_lang)
    ch_title = chapter_title or (tm.group(1) if tm else chapter_path.stem)
    ch_title = re.sub(r"&[0-9a-z]", "", ch_title).strip()
    newname = filename or f"{slug(ch_title)}_progression"
    g_title = group_title or ch_title.upper()

    counts = {
        "images_stripped": 0,
        "loot_rewards_removed": 0,
        "external_deps_dropped": 0,
        "external_links_dropped": 0,
        "lang_keys_dropped": 0,
    }

    if not keep_art:
        text, counts["images_stripped"] = strip_images(text)
    if not keep_loot:
        text, counts["loot_rewards_removed"] = strip_loot_rewards(text)

    own_old = set(QUEST_IDS.findall(text)) | {old_chapter}

    text, dropped, _ = prune_refs(text, own_old, "deps")
    counts["external_deps_dropped"] = dropped
    text, dropped, _ = prune_refs(text, own_old, "links")
    counts["external_links_dropped"] = dropped

    # deterministic restamp: key + old id (see restamp_book.py)
    key = seed or ""
    remap = restamp_book.build_remap(restamp_book.collect_old_ids([text]), key)
    text = restamp_book.restamp_text(text, remap)
    chapter_id = remap[old_chapter]
    own_new = {remap[i] for i in own_old if i in remap} | {chapter_id}

    # host-owned fields
    text = FILENAME_FIELD.sub(f'\tfilename: "{newname}"', text, count=1)
    if group_id:
        gid = group_id
        if not ftb_ids.is_loadable(gid):
            sys.exit(
                f"error: --group-id {gid} is not a loadable id "
                "(16 uppercase hex, < 2^63 — see ftb_ids.py)"
            )
    else:
        gid = ftb_ids.new_id(seed=f"{key}:group" if key else None)
    if GROUP_REF.search(text):
        text = GROUP_REF.sub(f'\tgroup: "{gid}"', text, count=1)
    else:
        text = FILENAME_FIELD.sub(
            f'\tfilename: "{newname}"\n\tgroup: "{gid}"', text, count=1
        )

    lang_lines = remap_chapter_lang(
        donor_lang, old_chapter, remap, own_new - {chapter_id}
    )
    total_donor_keys = len(re.findall(r"^\t(?:chapter|quest)\.", donor_lang, re.M))
    counts["lang_keys_dropped"] = max(0, total_donor_keys - len(lang_lines))
    lang_lines = [
        l for l in lang_lines if not l.startswith(f"\tchapter.{chapter_id}.title")
    ]
    lang_lines.append(f'\tchapter.{chapter_id}.title: "{ch_title}"')
    lang_lines.append(f'\tchapter_group.{gid}.title: "{g_title}"')

    quests = len(QUEST_IDS.findall(text))
    summary = (
        f"{newname}: chapter={chapter_id} group={gid} quests={quests} "
        f"lang_keys={len(lang_lines)} "
        + " ".join(f"{k}={v}" for k, v in counts.items())
    )

    # self-check before writing: these are the merge-killers
    problems = []
    if ftb_ids.find_unloadable(text):
        problems.append("unloadable id in chapter")
    if ftb_ids.find_unloadable("\n".join(lang_lines)):
        problems.append("unloadable id in lang")
    if re.search(r"__R\d+__", text):
        problems.append("templating residue")
    if not keep_loot and "table_id:" in text:
        problems.append("table_id survived")
    if problems:
        sys.exit(f"error: {newname}: " + "; ".join(problems))

    (out_dir / "chapters").mkdir(parents=True, exist_ok=True)
    (out_dir / "lang").mkdir(parents=True, exist_ok=True)
    (out_dir / "chapters" / f"{newname}.snbt").write_text(text, encoding="utf-8")
    (out_dir / "chapter_groups.snbt").write_text(
        '{\n\tchapter_groups: [\n\t\t{\n\t\t\tid: "%s"\n\t\t}\n\t]\n}\n' % gid,
        encoding="utf-8",
    )
    (out_dir / "lang" / "en_us.snbt").write_text(
        "{\n" + "\n".join(lang_lines) + "\n}\n", encoding="utf-8"
    )

    provenance = {
        "source_book": str(donor),
        "chapter_file": chapter_path.name,
        "chapter_id_old": old_chapter,
        "chapter_id": chapter_id,
        "group_id": gid,
        "title": ch_title,
        "filename": newname,
        "quests": quests,
        "lang_keys": len(lang_lines),
        "seed": seed,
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
    ap.add_argument("--keep-art", action="store_true")
    ap.add_argument("--keep-loot", action="store_true")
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

    raw = bool(args.chapter or args.title)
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

    selected_texts = [read_text(f) for f in chapters]
    selected_ids = collect_ids(selected_texts)

    # --- target collision (selected chapters only) -------------------------
    target_texts = [read_text(p) for p in sorted((book / "chapters").glob("*.snbt"))]
    collision = selected_ids & collect_ids(target_texts)
    if collision:
        print(
            f"error: id collision with the existing book: {sorted(collision)[:6]} "
            "(re-merge with a different --seed)",
            file=sys.stderr,
        )
        return 1

    # --- reward tables: a merge never copies them --------------------------
    target_tables = {}
    for tf in sorted((book / "reward_tables").glob("*.snbt")):
        m = re.search(r'^\s*id:\s*"([0-9A-F]{16})"', read_text(tf), re.M)
        if m:
            target_tables[table_long(m.group(1))] = tf.stem
    dangling = []
    for path, text in zip(chapters, selected_texts):
        for m in TABLE_ID.finditer(text):
            if int(m.group(1)) not in target_tables:
                dangling.append((path.name, m.group(1)))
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
        existing_items, _craftable = missing_item_resolver.index_jars(mods)
        missing = sorted(
            {
                i
                for text in selected_texts
                for i in ITEM_REF.findall(text)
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
    groups_text = read_text(groups_path) if groups_path.exists() else ""
    host_groups = group_ids(groups_text)
    host_lang = (
        read_text(book / "lang" / "en_us.snbt")
        if (book / "lang" / "en_us.snbt").exists()
        else ""
    )
    donor_lang_path = donor / "lang" / "en_us.snbt"
    donor_lang_text = read_text(donor_lang_path) if donor_lang_path.exists() else ""
    host_titles = {norm_title(t): gid for gid, t in group_titles(host_lang).items()}
    donor_titles = group_titles(donor_lang_text)

    group_map: dict[str, str] = {}
    groups_to_add: list[str] = []
    for path, text in zip(chapters, selected_texts):
        m = GROUP_REF.search(text)
        if not m:
            continue
        gid = m.group(2)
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
    for text in target_texts:
        gm = GROUP_REF.search(text)
        om = ORDER_FIELD.search(text)
        if gm and om:
            key = gm.group(2)
            order_by_group[key] = max(order_by_group.get(key, 0), int(om.group(2)))

    # --- transform chapter texts ------------------------------------------
    rewritten: list[tuple[Path, str, str]] = []
    for path, text in zip(chapters, selected_texts):
        gm = GROUP_REF.search(text)
        gid = gm.group(2) if gm else "0000000000000000"
        final_gid = group_map.get(gid, gid)
        if gm:
            text = GROUP_REF.sub(rf'\1"{final_gid}"', text, count=1)
        om = ORDER_FIELD.search(text)
        wanted = int(om.group(2)) if om else 0
        ceiling = order_by_group.get(final_gid, 0)
        if wanted <= ceiling:
            wanted = ceiling + 1
        order_by_group[final_gid] = wanted
        if om:
            text = ORDER_FIELD.sub(rf"\g<1>{wanted}", text, count=1)
        rewritten.append((path, text, final_gid))

    # --- plan --------------------------------------------------------------
    print(f"merge {len(rewritten)} chapter(s) into {book}")
    for path, _text, gid in rewritten:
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
    for path, _text, _gid in rewritten:
        shutil.copy2(path, backup / path.name)
    print(f"  backup: {backup}")

    # --- copy chapters, normalised to the book's line endings -------------
    target_nl = book_newline(book)
    for path, text, _gid in rewritten:
        write_text(book / "chapters" / path.name, text, target_nl)

    # --- groups ------------------------------------------------------------
    added_groups: list[str] = []
    if groups_to_add:
        if not groups_text:
            groups_text = "{\n\tchapter_groups: [\n\t]\n}\n"
        m = GROUPS_LIST.search(groups_text)
        if not m:
            print(
                "error: chapter_groups.snbt has no chapter_groups list", file=sys.stderr
            )
            return 1
        body = m.group(2)
        one_line = re.search(r"^\t\t\{ id: \"", body, re.M) is not None
        entry = lambda g: (
            f'\n\t\t{{ id: "{g}" }}'
            if one_line
            else f'\n\t\t{{\n\t\t\tid: "{g}"\n\t\t}}'
        )
        insertion = "".join(entry(g) for g in groups_to_add)
        groups_text = groups_text[: m.end(2)] + insertion + groups_text[m.end(2) :]
        write_text(groups_path, groups_text, target_nl)
        added_groups = list(groups_to_add)

    # --- lang --------------------------------------------------------------
    added_keys = skipped = 0
    lang_path = book / "lang" / "en_us.snbt"
    if donor_lang_text and lang_path.exists():
        # keep group titles only for groups we actually added/reused
        kept_groups = {group_map.get(g, g) for g in group_map} | set(added_groups)
        donor_kept = "\n".join(
            line
            for line in donor_lang_text.splitlines()
            if not (
                (m := re.match(r"^\tchapter_group\.([0-9A-F]{16})\.title:", line))
                and m.group(1) not in kept_groups
            )
        )
        existing = read_text(lang_path)
        merged, added_keys, skipped = merge_lang(existing, donor_kept)
        write_text(lang_path, merged, target_nl)

    # --- verify the group wiring actually landed --------------------------
    final_groups = group_ids(read_text(groups_path)) if groups_path.exists() else set()
    missing_groups = {
        final_gid
        for _p, _t, final_gid in rewritten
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
