#!/usr/bin/env python3
"""M1 helper: list AutoQuestGen goals available for a mods folder.

Caches the (slow) scan as a pickle next to the output so later steps skip it.
Usage: python list_goals.py <mods_dir> <cache.pkl> [query]
"""

import hashlib
import json
import os
import pickle
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import questenv  # noqa: E402

# AutoQuestGen checkout: env QUESTGEN_AAG, or work/ next to this skill's scripts dir
_aag = os.environ.get("QUESTGEN_AAG") or str(
    Path(__file__).resolve().parent.parent / "work" / "AutoQuestGen"
)
sys.path.insert(0, _aag)

import autoquestgen  # noqa: E402
from quest_goal_language import available_goals  # noqa: E402


def log(msg=""):
    print(msg, flush=True)


mods = Path(sys.argv[1])
cache = Path(sys.argv[2])
query = sys.argv[3] if len(sys.argv) > 3 else ""
refresh = "--refresh" in sys.argv


def mods_manifest(folder: Path) -> str:
    """Fingerprint the mods folder so a stale cache can be detected."""
    h = hashlib.sha1()
    for jar in sorted(folder.glob("*.jar")):
        st = jar.stat()
        h.update(f"{jar.name}:{st.st_size}\n".encode())
    return h.hexdigest()


stamp = cache.with_suffix(cache.suffix + ".json")
current = mods_manifest(mods)
if cache.exists() and not refresh:
    cached = {}
    if stamp.exists():
        try:
            cached = json.loads(stamp.read_text(encoding="utf-8"))
        except json.JSONDecodeError:
            cached = {}
    if cached.get("mods_manifest") and cached["mods_manifest"] != current:
        log(
            "WARN cache was built from a different mods folder (pack changed?) — "
            "pass --refresh to rescan"
        )
    elif not cached:
        log("WARN cache has no provenance stamp; contents may be stale")
    with cache.open("rb") as fh:
        scan = pickle.load(fh)
    log("loaded scan from cache")
else:
    scan = autoquestgen.scan_mods(mods, 400, log)
    with cache.open("wb") as fh:
        pickle.dump(scan, fh)
    stamp.write_text(
        json.dumps(
            {
                "mods_dir": str(mods),
                "mods_manifest": current,
                "autoquestgen": str(_aag),
                "created": questenv.now_iso(),
            },
            indent=1,
        )
        + "\n",
        encoding="utf-8",
    )
    log("scan cached")

sel = [m["mod_id"] for m in scan["mods"]]
goals = available_goals(scan, sel, query=query, limit=60)
log(f"{len(goals)} goal(s) for query={query!r}")
for g in goals:
    kind = g.get("kind", "?")
    log(f"  [{kind}] {g.get('label') or g.get('title')}  <-  {g.get('target')}")
