#!/usr/bin/env python3
"""Check that the client actually loaded the book that is on disk.

Readiness is not correctness: the bridge can report
`questsSynchronized: true, ready: true` while FTB Quests has silently dropped
or re-id'd half the chapters you just merged. The only honest check is to
compare what the game thinks the book is (`GET /quests`) with the files on
disk, joined on the chapter `filename`.

Detects, per chapter:
  missing        on disk, absent from the loaded book
  re-id'd        same filename, different id (a high-bit id was regenerated —
                 see ftb_ids.py; the lang keys are now orphaned)
  blank title    loaded chapter has an empty title (lang key lost)
  group fallback loaded group is the default 0000000000000000 while the file
                 names a real group
  extra          loaded, not on disk (stale book in memory)

usage:
  python verify_load.py <instance_minecraft_dir> [--book DIR] [--json]
  python verify_load.py <book_dir> --check-endings          # offline

--check-endings folds the old normalize_newlines.py: it never touches the
bridge — it reports mixed CRLF/LF in the book (FTB Quests writes CRLF, so a
mixed book gets rewritten line-by-line on the next in-game save) and exits 1
when inconsistent. Exit 0 = clean, 1 = anomalies/mixed, 2 = the bridge is
unreachable.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import urllib.error
import urllib.request
from pathlib import Path

FILENAME = re.compile(r'^\tfilename:\s*"([^"]+)"', re.M)
CHAPTER_ID = re.compile(r'^\tid:\s*"([0-9A-F]{16})"', re.M)
GROUP = re.compile(r'^\tgroup:\s*"([0-9A-F]{16})"', re.M)
QUEST_ID = re.compile(r'^\t\t\tid:\s*"([0-9A-F]{16})"', re.M)
DEFAULT_GROUP = "0000000000000000"


def http_json(base: str, token: str, path: str, timeout: int = 10):
    req = urllib.request.Request(
        f"{base}{path}", headers={"Authorization": f"Bearer {token}"}
    )
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        return json.loads(resp.read().decode("utf-8"))


def disk_chapters(book: Path) -> dict[str, dict]:
    lang = book / "lang" / "en_us.snbt"
    lang_text = (
        lang.read_text(encoding="utf-8", errors="replace") if lang.exists() else ""
    )
    out: dict[str, dict] = {}
    for path in sorted((book / "chapters").glob("*.snbt")):
        text = path.read_text(encoding="utf-8", errors="replace")
        fm = FILENAME.search(text)
        cm = CHAPTER_ID.search(text)
        gm = GROUP.search(text)
        name = fm.group(1) if fm else path.stem
        cid = cm.group(1) if cm else ""
        title = ""
        if cid:
            tm = re.search(rf'chapter\.{cid}\.title:\s*"([^"]*)"', lang_text)
            title = re.sub(r"&[0-9a-z]", "", tm.group(1)).strip() if tm else ""
        out[name] = {
            "file": path.name,
            "id": cid,
            "title": title,
            "group": gm.group(1) if gm else DEFAULT_GROUP,
            "quests": len(set(QUEST_ID.findall(text))),
        }
    return out


def live_chapters(payload: dict) -> dict[str, dict]:
    out: dict[str, dict] = {}
    for group in payload.get("chapterGroups") or []:
        gid = str(group.get("id", ""))
        for ch in group.get("chapters") or []:
            if not isinstance(ch, dict):
                continue
            name = (
                ch.get("filename") or ch.get("chapterFilename") or str(ch.get("id", ""))
            )
            out[name] = {
                "id": str(ch.get("id", "")),
                "title": re.sub(r"&[0-9a-z]", "", str(ch.get("title") or "")).strip(),
                "group": gid,
                "quests": len(ch.get("quests") or []),
            }
    return out


def book_files(book: Path) -> list[Path]:
    files = [
        book / name
        for name in ("chapter_groups.snbt", "data.snbt")
        if (book / name).exists()
    ]
    for pattern in ("chapters/*.snbt", "lang/*.snbt", "reward_tables/*.snbt"):
        files.extend(sorted(book.glob(pattern)))
    return files


def check_endings(book: Path, fix: str | None = None) -> int:
    """Offline line-endings report, optionally repaired (`--fix-endings`)."""
    files = book_files(book)
    if not files:
        print(f"error: no book files under {book}", file=sys.stderr)
        return 2
    mixed: list[Path] = []
    kinds: set[str] = set()
    per_kind = {"crlf": 0, "lf": 0}
    for path in files:
        data = path.read_bytes()
        crlf = data.count(b"\r\n")
        lf = data.count(b"\n") - crlf
        kind = "crlf" if crlf and not lf else "lf" if lf and not crlf else "empty"
        if crlf and lf:
            kind = "mixed"
            mixed.append(path)
        elif crlf:
            kinds.add("crlf")
            per_kind["crlf"] += 1
        elif lf:
            kinds.add("lf")
            per_kind["lf"] += 1
        flag = "  !! mixed" if crlf and lf else ""
        print(
            f"  {path.relative_to(book)!s:<44} {kind:<6} {crlf:>5} CRLF {lf:>5} LF{flag}"
        )
    inconsistent = bool(mixed) or len(kinds) > 1
    if inconsistent and fix:
        target = (
            "\r\n"
            if fix == "crlf"
            else (
                "\n"
                if fix == "lf"
                else ("\r\n" if per_kind["crlf"] >= per_kind["lf"] else "\n")
            )
        )
        changed = 0
        for path in files:
            data = path.read_bytes()
            body = data.replace(b"\r\n", b"\n").replace(b"\r", b"\n")
            if target != "\n":
                body = body.replace(b"\n", target.encode())
            if body != data:
                path.write_bytes(body)
                changed += 1
        print(
            f"normalised {changed} file(s) to {'CRLF' if target != chr(10) else 'LF'}"
        )
        return 0
    if inconsistent:
        print("BOOK IS MIXED: FTB Quests will rewrite every line on its next save.")
        print(
            "repair: --fix-endings crlf (or 'dominant'), or stop the client and "
            "re-save once in game"
        )
        return 1
    print(
        f"{len(files)} file(s), endings consistent ({'/'.join(sorted(kinds)) or 'empty'})"
    )
    return 0


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("minecraft", help="instance minecraft/ dir")
    ap.add_argument("--book", help="book dir (default: config/ftbquests/quests)")
    ap.add_argument("--json", action="store_true", help="machine-readable output")
    ap.add_argument(
        "--check-endings",
        action="store_true",
        help="offline: report mixed CRLF/LF and exit 1; no bridge needed",
    )
    ap.add_argument(
        "--fix-endings",
        choices=("crlf", "lf", "dominant"),
        help="offline: rewrite every book file to one line ending "
        "(crlf, lf, or the majority); implies --check-endings",
    )
    args = ap.parse_args(argv[1:])

    mc = Path(args.minecraft)
    book = Path(args.book) if args.book else mc / "config/ftbquests/quests"

    if args.check_endings or args.fix_endings:
        return check_endings(book, args.fix_endings)

    runtime = mc / "config/ftbquests-bridge/runtime.json"
    if not runtime.exists():
        print(f"error: no bridge runtime at {runtime}", file=sys.stderr)
        return 2
    rcfg = json.loads(runtime.read_text(encoding="utf-8"))
    base = f"http://127.0.0.1:{rcfg.get('port', 25599)}"
    token = rcfg.get("token", "")

    try:
        health = http_json(base, token, "/health")
        payload = http_json(base, token, "/quests")
    except (urllib.error.URLError, OSError, json.JSONDecodeError) as exc:
        print(f"error: bridge unreachable at {base}: {exc}", file=sys.stderr)
        return 2

    disk = disk_chapters(book)
    live = live_chapters(payload)
    by_id = {v["id"]: (k, v) for k, v in live.items() if v["id"]}
    by_title = {v["title"]: k for k, v in live.items() if v["title"]}

    anomalies = []
    rows = []
    for name, d in sorted(disk.items()):
        if name in live:
            lv = live[name]
            status = "ok"
            if lv["id"] != d["id"]:
                status = "re-id'd"
            elif not lv["title"]:
                status = "blank title"
            elif lv["group"] == DEFAULT_GROUP and d["group"] != DEFAULT_GROUP:
                status = "group fallback"
            elif lv["quests"] and d["quests"] and lv["quests"] != d["quests"]:
                status = "quest count"
        elif by_title.get(d["title"]):
            lv = live[by_title[d["title"]]]
            status = "re-id'd"
        elif by_id.get(d["id"]):
            lv = live[by_id[d["id"]][0]]
            status = "ok"
        else:
            lv = {"id": "", "title": "", "group": "", "quests": 0}
            status = "missing"
        rows.append(
            {
                "chapter": name,
                "status": status,
                "disk_id": d["id"],
                "live_id": lv["id"],
                "title": d["title"],
                "group": lv["group"],
            }
        )
        if status != "ok":
            anomalies.append(rows[-1])

    extras = [
        {"chapter": name, "status": "extra", "live_id": v["id"], "title": v["title"]}
        for name, v in sorted(live.items())
        if name not in disk
    ]
    anomalies += extras

    if args.json:
        print(
            json.dumps(
                {
                    "health": health,
                    "chapters": rows,
                    "extra": extras,
                    "ok": not anomalies,
                },
                indent=1,
            )
        )
    else:
        print(
            f"health: questsLoaded={health.get('questsLoaded')} "
            f"readOnly={health.get('readOnly')} "
            f"protocol={health.get('protocolVersion')}"
        )
        width = max((len(r["chapter"]) for r in rows), default=10)
        for r in rows:
            mark = "ok " if r["status"] == "ok" else "!! "
            print(
                f"  {mark}{r['chapter']:<{width}}  {r['status']:<14}"
                f" disk={r['disk_id']} live={r['live_id']}"
            )
        for e in extras:
            print(f"  !! {e['chapter']:<{width}}  extra (stale book in memory?)")
        print(
            f"{len(rows) - len([a for a in anomalies if a['status'] != 'extra'])}"
            f"/{len(rows)} chapter(s) loaded as written; {len(anomalies)} anomaly(ies)"
        )
        if anomalies:
            print(
                "hint: missing/re-id'd/blank-title almost always means an id >= 2^63 "
                "(ftb_ids.py) or a client that is still running an older book — stop "
                "the client, re-check the files, relaunch."
            )

    return 1 if anomalies else 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
