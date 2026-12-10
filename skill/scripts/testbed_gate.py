#!/usr/bin/env python3
"""Headless verification tier: boot a throwaway server on a questgen book.

`verify_load.py` checks what the game kept after a boot on the REAL instance.
This boots a THROWAWAY server instead — the vendored FUQ testbed (portable
JDK + NeoForge, nothing installed system-wide, everything under
`<fuq>/testbed/`) — and asks the actual mod. It catches the one class of
failure the offline gates cannot see: a quest with a typo'd item loads
"successfully" — FTB Quests substitutes a placeholder and still reports a
happy quest count — and shows a barrier block in game. The only signal is a
line from Minecraft itself:

    [Server thread/ERROR] [minecraft/ItemStack]: Tried to load invalid item:
      'Unknown registry key ...: minecraft:crafting_tables'

    python testbed_gate.py <book_dir> <pack_mc_dir-or-mods_dir> [--expect-quests N]

`<book_dir>` is a questgen book (chapters/, lang/, ...); `<pack_mc_dir>` is
the instance minecraft/ dir (its mods/ is staged into the server). By default
the gate expects the server to load exactly the quest count the book has on
disk, so a silently dropped chapter fails too.

One-time setup — this is FUQ's testbed, run its own command (about 700 MB;
running a server means accepting the Minecraft EULA, so `--accept-eula` is
explicit and never implied):

    python3 <fuq-tools>/testbed.py setup --accept-eula

usage via the pipeline:  generate_book.sh <pack> <out> --testbed
"""

from __future__ import annotations

import argparse
import os
import shutil
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import questenv  # noqa: E402

sys.path.insert(0, questenv.fuq_tools_dir())
import testbed  # noqa: E402

sys.path.insert(0, str(Path(__file__).resolve().parent))


def book_quest_count(book: Path) -> int:
    """Quests the book declares on disk (all chapters)."""
    import snbtio

    total = 0
    for path in sorted((book / "chapters").glob("*.snbt")):
        data, _nl = snbtio.read_file(path)
        quests = data.get("quests")
        if isinstance(quests, list):
            total += len(quests)
    return total


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description="Boot the FUQ testbed on a book")
    ap.add_argument("book", help="questgen book dir (chapters/, lang/, ...)")
    ap.add_argument("pack", help="instance minecraft/ dir (mods/ staged) or mods dir")
    ap.add_argument(
        "--expect-quests",
        type=int,
        default=None,
        help="fail unless the server loads exactly this many quests "
        "(default: the book's own quest count)",
    )
    ap.add_argument("--timeout", type=int, default=300, help="boot budget in seconds")
    args = ap.parse_args(argv[1:])

    book = Path(args.book)
    if not (book / "chapters").is_dir():
        print(f"error: {book} has no chapters/ dir", file=sys.stderr)
        return 2
    pack = Path(args.pack)
    mods = pack / "mods" if (pack / "mods").is_dir() else pack
    if not mods.is_dir():
        print(f"error: no mods dir under {pack}", file=sys.stderr)
        return 2

    if not testbed.java_bin().exists() or not (testbed.SERVER_DIR / "run.sh").exists():
        print(
            "error: testbed is not set up — run `python3 "
            f"{Path(questenv.fuq_tools_dir()) / 'testbed.py'} setup --accept-eula` "
            "(~700 MB; accepting the EULA is explicit, never implied)",
            file=sys.stderr,
        )
        return 1
    eula = testbed.SERVER_DIR / "eula.txt"
    if not eula.exists() or "eula=true" not in eula.read_text():
        print(
            "error: the Minecraft EULA has not been accepted — rerun testbed "
            "setup with --accept-eula",
            file=sys.stderr,
        )
        return 1

    expected = args.expect_quests
    if expected is None:
        expected = book_quest_count(book)
        print(f"expecting the book's own quest count: {expected}")

    staged, missing = testbed.stage_mods(all_mods=True, reference=[mods])
    print(f"staged {staged} mod jar(s) from {mods}")
    if missing:
        print(
            f"WARN {len(missing)} FTB core jar(s) not found in the pack: "
            f"{missing} — FTB Quests must be among the pack's mods",
            file=sys.stderr,
        )

    quests_dir = testbed.SERVER_DIR / "config" / "ftbquests" / "quests"
    if quests_dir.exists():
        shutil.rmtree(quests_dir)  # always a clean install, never a merge
    quests_dir.mkdir(parents=True)
    for name in ("chapters", "lang", "reward_tables"):
        if (book / name).is_dir():
            shutil.copytree(book / name, quests_dir / name)
    for name in ("chapter_groups.snbt", "data.snbt"):
        if (book / name).is_file():
            shutil.copy2(book / name, quests_dir / name)

    world = testbed.SERVER_DIR / "questtest"
    if world.exists():
        shutil.rmtree(world)

    log_path = testbed.TESTBED / "server-run.log"
    print(f"\nbooting server (up to {args.timeout}s)...")
    env_path = f"{testbed.JDK_DIR / 'bin'}:{os.environ.get('PATH', '')}"
    with open(log_path, "w") as log:
        process = subprocess.Popen(
            ["./run.sh", "nogui"],
            cwd=testbed.SERVER_DIR,
            stdin=subprocess.PIPE,
            stdout=log,
            stderr=subprocess.STDOUT,
            text=True,
            env={**os.environ, "PATH": env_path},
        )
        try:
            process.communicate(input="stop\n", timeout=args.timeout)
        except subprocess.TimeoutExpired:
            process.kill()
            process.communicate()

    log_text = log_path.read_text(errors="replace")
    ok, notes = testbed.analyse(log_text, {"quests": expected})

    print()
    for note in notes:
        print(f"  {note}")
    print(f"\nlog: {log_path}")
    print("\nPASS — the book loaded cleanly." if ok else "\nFAIL — see above.")
    return 0 if ok else 1


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
