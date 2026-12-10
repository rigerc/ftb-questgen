#!/usr/bin/env python3
"""Self-test for the questgen scripts. No network, no game, no JDK, no Node.

Three tiers, one entry point (default: unit + contract):

  unit        ids, lint rules (table-driven), upconvert, layout geometry,
              restamp, verify_load mapping, plus TWO subprocess tests that
              only prove the CLIs still work
  contract    prep shim + merge as one command (raw donor -> merged book),
              CRLF preservation, id collisions, the double-run determinism
              test and the golden snapshot
  integration opt-in (needs QUESTGEN_INTEGRATION_MODS + an AutoQuestGen
              checkout with a prepared .venv): real generate on a 1-jar
              mods dir, then merge

Fixtures live on disk under scripts/tests/fixtures/ (donor/, host-crlf/)
and are copied into a per-run temp dir; nothing is built from f-strings.
The golden snapshot is scripts/tests/golden/merged/.

Determinism contract: subprocesses run with PYTHONHASHSEED=0 so set/dict
iteration order cannot leak into output; the determinism test runs merge
twice with the same --seed and a frozen QUESTGEN_NOW and asserts
byte-identical trees; the golden test pins the merged output.

usage:
  python selftest.py [--tier unit,contract|all] [-v] [--json] [--keep]
Exit 0 = all selected tests passed.
"""

from __future__ import annotations

import argparse
import contextlib
import io
import zipfile
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parent
TESTS = SCRIPTS / "tests"
FIXTURES = TESTS / "fixtures"
sys.path.insert(0, str(SCRIPTS))
import ftb_ids  # noqa: E402
import layout_check  # noqa: E402
import merge_book  # noqa: E402
import restamp_book  # noqa: E402
import snbt_lint  # noqa: E402

SUBPROCESS_ENV = {**os.environ, "PYTHONHASHSEED": "0"}

VERBOSE = False
KEEP = False
TMP: Path | None = None
PASSED = 0
FAILED: list[str] = []
TIMINGS: list[dict] = []

# ids used by the donor fixture (kept here for readable assertions)
CH = "7C2B54A950662844"
G = "1111111111111111"
EXTERNAL = "151319FC99A91516"


def check(name: str, cond: bool, detail: str = "") -> None:
    global PASSED
    if cond:
        PASSED += 1
        if VERBOSE:
            print(f"  ok   {name}")
    else:
        FAILED.append(name)
        print(f"  FAIL {name}" + (f"\n       {detail}" if detail else ""))


def call(fn, argv: list[str], expect: int | None = 0, env: dict | None = None):
    """Run a script's main(argv) IN-PROCESS; returns (stdout, stderr).

    SystemExit and the script's return code are both honoured. Restores
    os.environ afterwards so env knobs (QUESTGEN_NOW, TMPDIR, seeds) stay
    per-test.
    """
    saved = dict(os.environ)
    if env:
        os.environ.update(env)
    out, err = io.StringIO(), io.StringIO()
    code = 0
    try:
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            try:
                rc = fn(argv)
                code = 0 if rc is None else int(rc)
            except SystemExit as exc:
                code = exc.code if isinstance(exc.code, int) else (1 if exc.code else 0)
    finally:
        os.environ.clear()
        os.environ.update(saved)
    if expect is not None and code != expect:
        raise AssertionError(
            f"{fn.__module__}.main({argv}) -> {code} (want {expect})\n"
            f"stdout:\n{out.getvalue()}\nstderr:\n{err.getvalue()}"
        )
    return out.getvalue(), err.getvalue()


def run(args: list[str], expect: int = 0, env: dict | None = None):
    """A real subprocess (only for the two CLI tests + integration)."""
    proc = subprocess.run(
        [sys.executable, *args],
        capture_output=True,
        text=True,
        timeout=120,
        env={**SUBPROCESS_ENV, **(env or {})},
    )
    if VERBOSE:
        print(proc.stdout)
        print(proc.stderr, file=sys.stderr)
    if proc.returncode != expect:
        raise AssertionError(
            f"{' '.join(args)} -> {proc.returncode} (want {expect})\n"
            f"{proc.stdout}\n{proc.stderr}"
        )
    return proc


# --- fixtures ---------------------------------------------------------------


def fresh(name: str, src: str) -> Path:
    """A mutable copy of a checked-in fixture."""
    dest = TMP / name
    shutil.copytree(FIXTURES / src, dest)
    return dest


def donor_book(name: str = "donor") -> Path:
    return fresh(name, "donor")


def host_book(name: str = "instance/minecraft/config/ftbquests/quests") -> Path:
    """The CRLF host book in its instance-shaped path (for the live guard)."""
    dest = TMP / name
    dest.parent.mkdir(parents=True, exist_ok=True)
    shutil.copytree(FIXTURES / "host-crlf", dest)
    return dest


def tree(base: Path) -> dict[str, bytes]:
    return {
        p.relative_to(base).as_posix(): p.read_bytes()
        for p in sorted(base.rglob("*"))
        if p.is_file()
    }


def chapter_id_of(stdout: str) -> str:
    for line in stdout.splitlines():
        s = line.strip()
        if s.startswith("chapter_id: "):
            return s.removeprefix("chapter_id: ")
    return ""


# --- unit tier --------------------------------------------------------------


def test_ids() -> None:
    print("ftb_ids")
    ids = {ftb_ids.new_id() for _ in range(200)}
    check("all minted ids loadable", all(ftb_ids.is_loadable(i) for i in ids))
    check("no first digit 8-F", all(i[0] in "01234567" for i in ids))
    check("minted ids are unique", len(ids) == 200)
    check(
        "safe_hexid repairs a high-bit id",
        ftb_ids.is_loadable(ftb_ids.safe_hexid("93DF3A1D114E8021")),
    )
    check(
        "safe_hexid is a no-op on a low id",
        ftb_ids.safe_hexid("143AD406A3C93E7D") == "143AD406A3C93E7D",
    )
    check(
        "deterministic seeding is stable",
        ftb_ids.new_id(seed="x") == ftb_ids.new_id(seed="x"),
    )
    check(
        "find_unloadable sees chapter ids and lang keys",
        ftb_ids.find_unloadable(
            'id: "93DF3A1D114E8021"\n\tquest.8D42D68BBF7B1109.title: "x"'
        )
        == ["8D42D68BBF7B1109", "93DF3A1D114E8021"],
    )
    saved = os.environ.get(ftb_ids.ENV_SEED)
    try:
        os.environ[ftb_ids.ENV_SEED] = "env-seed"
        first = [ftb_ids.new_id() for _ in range(3)]
        os.environ.pop(ftb_ids.ENV_SEED, None)
        ftb_ids._counter = 0
        second = []
        os.environ[ftb_ids.ENV_SEED] = "env-seed"
        for _ in range(3):
            second.append(ftb_ids.new_id())
        check(
            "QUESTGEN_ID_SEED makes unseeded minting reproducible",
            first == second,
            f"{first} != {second}",
        )
        check("env-seeded ids stay distinct", len(set(first)) == 3, str(first))
    finally:
        os.environ.pop(ftb_ids.ENV_SEED, None)
        if saved is not None:
            os.environ[ftb_ids.ENV_SEED] = saved


# lint cases: (name, mutation(chapter_text, lang_text) -> (c, l), expected code)
LINT_CASES = [
    (
        "R13 flags a high-bit chapter id",
        lambda c, l: (
            c.replace("1B1B1B1B1B1B1B1B", "93DF3A1D114E8021"),
            l.replace("1B1B1B1B1B1B1B1B", "93DF3A1D114E8021"),
        ),
        "R13",
    ),
    (
        "R20 hard-flags a stage task (FTB silently rewrites it to custom)",
        lambda c, l: (c.replace('type: "checkmark"', 'type: "stage"'), l),
        "R20",
    ),
    (
        "R20 warns on a location task (pins world coordinates)",
        lambda c, l: (c.replace('type: "checkmark"', 'type: "location"'), l),
        "R20",
    ),
    (
        "R9 flags templating residue",
        lambda c, l: (
            c.replace(
                'id: "1C1C1C1C1C1C1C1C"',
                'id: "1C1C1C1C1C1C1C1C"\n\t\t\ttable_id: __R7__786L',
            ),
            l,
        ),
        "R9",
    ),
    (
        "R8 flags a table_id with no reward table",
        lambda c, l: (
            c.replace(
                'id: "1C1C1C1C1C1C1C1C"',
                'id: "1C1C1C1C1C1C1C1C"\n\t\t\trewards: [{\n'
                '\t\t\t\t\tid: "1212121212121212"\n'
                "\t\t\t\t\ttable_id: 2492709722703021786L\n"
                '\t\t\t\t\ttype: "choice"\n\t\t\t\t}]',
            ),
            l,
        ),
        "R8",
    ),
    (
        "R11 flags an unknown group",
        lambda c, l: (
            c.replace('group: "1A1A1A1A1A1A1A1A"', 'group: "1F1F1F1F1F1F1F1F"'),
            l,
        ),
        "R11",
    ),
    (
        "R14 flags an unknown task type",
        lambda c, l: (c.replace('type: "checkmark"', 'type: "frobnicate"'), l),
        "R14",
    ),
    (
        "R14 flags a kill task with no entity field",
        lambda c, l: (c.replace('type: "checkmark"', 'type: "kill"'), l),
        "R14",
    ),
    (
        "R16 flags a custom reward with no handler",
        lambda c, l: (
            c.replace(
                'id: "1C1C1C1C1C1C1C1C"',
                'id: "1C1C1C1C1C1C1C1C"\n\t\t\trewards: [{\n'
                '\t\t\t\t\tid: "1616161616161616"\n'
                '\t\t\t\t\ttype: "custom"\n\t\t\t\t}]',
            ),
            l,
        ),
        "R16",
    ),
    (
        "R17 flags an invalid color code",
        lambda c, l: (
            c,
            l + '\tquest.1C1C1C1C1C1C1C1C.quest_desc: ["&gbad"]\n',
        ),
        "R17",
    ),
    (
        "R3 flags an empty chapter title",
        lambda c, l: (
            c,
            l.replace(
                'chapter.1B1B1B1B1B1B1B1B.title: "Welcome"',
                'chapter.1B1B1B1B1B1B1B1B.title: ""',
            ),
        ),
        "R3",
    ),
    (
        "R3 flags a title of only color codes",
        lambda c, l: (
            c,
            l.replace(
                'chapter.1B1B1B1B1B1B1B1B.title: "Welcome"',
                'chapter.1B1B1B1B1B1B1B1B.title: "&e&l"',
            ),
        ),
        "R3",
    ),
    (
        "R18 flags a group with no lang title",
        lambda c, l: (
            c,
            l.replace(
                'chapter_group.1A1A1A1A1A1A1A1A.title: "GETTING STARTED"',
                'chapter_group.1A1A1A1A1A1A1A1A.subtitle: "GETTING STARTED"',
            ),
        ),
        "R18",
    ),
]


def test_qid() -> None:
    print("computed ids (--module)")
    import merge_book
    import snbtio

    import questenv  # noqa: F401  (side effect: fuq tools dir)

    sys.path.insert(0, questenv.fuq_tools_dir())
    import qid

    MODULE = 0x70
    host_a = host_book("qid-a/instance/minecraft/config/ftbquests/quests")
    host_b = host_book("qid-b/instance/minecraft/config/ftbquests/quests")
    donor = donor_book("qid-donor")
    env = {"TMPDIR": str(TMP), "QUESTGEN_SKIP_LIVE_CHECK": "1"}

    call(
        merge_book.main,
        [
            "merge_book.py",
            str(host_a),
            str(donor),
            "--chapter",
            "Fixture Mod",
            "--module",
            "0x70",
        ],
        env=env,
    )
    # same input + module => identical bytes (no seed involved)
    call(
        merge_book.main,
        [
            "merge_book.py",
            str(host_b),
            str(donor),
            "--chapter",
            "Fixture Mod",
            "--module",
            "112",
        ],
        env=env,
    )
    a = tree(host_a)
    check(
        "computed ids are reproducible (0x70 == decimal 112)",
        a == tree(host_b),
        "\n".join(
            sorted(
                {
                    k
                    for k in a.keys() | tree(host_b).keys()
                    if a.get(k) != tree(host_b).get(k)
                }
            )
        ),
    )

    chapter_path = host_a / "chapters" / "fixture_mod_progression.snbt"
    data, _nl = snbtio.read_file(chapter_path)
    check(
        "chapter id computed from module + slot",
        data["id"] == qid.qid(MODULE, 1, "chapter", 0, 1),
        str(data["id"]),
    )
    check(
        "group id computed module-wide",
        data["group"] == qid.qid(MODULE, 0, "chapter_group", 0, 1),
        str(data["group"]),
    )
    quest_ids = sorted(str(q["id"]) for q in data["quests"])
    check(
        "quest ids computed per owner slot",
        quest_ids == [qid.qid(MODULE, 1, "quest", owner, 0) for owner in (1, 2, 3)],
        str(quest_ids),
    )
    check(
        "every computed id is a loadable positive long",
        all(fuqids_ok(str(i)) for i in [data["id"], data["group"], *quest_ids]),
        str([data["id"], data["group"], *quest_ids]),
    )

    # conservative renumbering: a second pass keeps every id it already gave
    remap = fuqids_remap(data, MODULE)
    check(
        "re-merging (re-run of chapter_remap) renumbers nothing",
        all(old == new for old, new in remap.items()),
        str({k: v for k, v in remap.items() if k != v}),
    )


def fuqids_ok(hex_id: str) -> bool:
    import fuqids

    return fuqids.is_loadable(hex_id)


def fuqids_remap(data: dict, module: int) -> dict:
    import fuqids

    return fuqids.chapter_remap(data, module)


def test_lint_table() -> None:
    print("snbt_lint (table-driven)")
    for n, (name, mutation, code) in enumerate(LINT_CASES):
        book = host_book(f"lint/{code}-{n}")
        ch = book / "chapters" / "welcome.snbt"
        lang = book / "lang" / "en_us.snbt"
        c, l = mutation(ch.read_text(), lang.read_text())
        ch.write_text(c)
        lang.write_text(l)
        findings = snbt_lint.lint(book)
        check(name, any(f"({code})" in f for f in findings), "\n".join(findings))
    book = host_book("lint/clean")
    findings = snbt_lint.lint(book)
    check(
        "clean fixture host lints hard-free",
        not [f for f in findings if not f.startswith("WARN ")],
        "\n".join(findings),
    )

    # R15: data.snbt schema — enum, boolean, numeric and unknown keys
    book = host_book("lint/r15")
    (book / "data.snbt").write_text(
        "{\n"
        "\tversion: 13\n"
        '\tprogression_mode: "freeform"\n'
        "\tdefault_consume_items: maybe\n"
        "\tgrid_scale: big\n"
        "\tunknown_tweak: 1\n"
        "}\n"
    )
    findings = snbt_lint.lint(book)
    check(
        "R15 flags bad enum/boolean/numeric fields",
        sum("(R15)" in f for f in findings) >= 3,
        "\n".join(findings),
    )
    check(
        "R15 warns on an unknown data.snbt key",
        any("(R15)" in f and "unknown key" in f for f in findings),
        "\n".join(findings),
    )

    # R16 handler side: a customReward binding to an id not in the book.
    # The kubejs dir is placed inside the book dir so the check cannot leak
    # into other tests via the shared TMP root.
    book = host_book("lint/r16-handler")
    scripts = book / "kubejs" / "server_scripts"
    scripts.mkdir(parents=True)
    (scripts / "rewards.js").write_text(
        "FTBQuestsEvents.customReward('2626262626262626', event => {\n"
        "    event.player.give(Item.of('minecraft:diamond', 1))\n"
        "})\n"
    )
    findings = snbt_lint.lint(book)
    check(
        "R16 flags a customReward handler with no matching reward",
        any("(R16)" in f and "2626262626262626" in f for f in findings),
        "\n".join(findings),
    )
    (scripts / "wrong.js").write_text(
        "FTBQuestsKubeJSEvents.customReward('1C1C1C1C1C1C1C1C', event => {})\n"
    )
    findings = snbt_lint.lint(book)
    check(
        "R16 flags the wrong KubeJS event name",
        any("(R16)" in f and "FTBQuestsKubeJSEvents" in f for f in findings),
        "\n".join(findings),
    )

    # R19: crate-named reward tables want a rarity preset word
    book = host_book("lint/r19-crate")
    tables = book / "reward_tables"
    tables.mkdir()
    (tables / "common_crate.snbt").write_text(
        '{\n\tid: "2297E2492DE046DA"\n\tloot_size: 1\n\trewards: []\n}\n'
    )
    (tables / "mystery_crate.snbt").write_text(
        '{\n\tid: "2297E2492DE046DB"\n\tloot_size: 1\n\trewards: []\n}\n'
    )
    findings = snbt_lint.lint(book)
    check(
        "R19 flags a crate table with no rarity word",
        any("(R19)" in f and "mystery_crate" in f for f in findings),
        "\n".join(findings),
    )
    check(
        "R19 does not flag a rarity-named crate",
        not any("(R19)" in f and "common_crate" in f for f in findings),
        "\n".join(findings),
    )


def test_upconvert() -> None:
    print("snbt_upconvert description move")
    donor = donor_book("upconvert")
    ch = donor / "chapters" / "mod_chapter.snbt"
    text = ch.read_text().replace(
        '\t\t\tdependencies: ["%s" "1A1A1A1A1A1A1AA1"]' % EXTERNAL,
        '\t\t\tdependencies: ["%s" "1A1A1A1A1A1A1AA1"]\n'
        '\t\t\tdescription: ["&7moved by upconvert"]' % EXTERNAL,
    )
    ch.write_text(text)
    import snbt_upconvert

    call(snbt_upconvert.main, ["snbt_upconvert.py", str(donor)])
    after = ch.read_text()
    lang = (donor / "lang" / "en_us.snbt").read_text()
    check(
        "inline description removed", "&7moved by upconvert" not in after, after[:400]
    )
    check("description written to lang", "&7moved by upconvert" in lang)
    check("no inline 3-tab description left", "\t\t\tdescription: [" not in after)


def test_layout() -> None:
    print("layout_check")
    donor = donor_book("layout")
    f = layout_check.findings(donor)
    check(
        "fixture donor reports 0 hard layout findings",
        not [x for x in f if not x.startswith("WARN ")],
        "\n".join(f),
    )

    def synth(name: str, quests: str) -> Path:
        book = TMP / name
        (book / "chapters").mkdir(parents=True)
        (book / "lang").mkdir()
        (book / "chapters" / "one.snbt").write_text(
            '{\n\tfilename: "one"\n\tid: "1B1B1B1B1B1B1B1B"\n\tquests: [\n'
            + quests
            + "\t]\n}\n"
        )
        (book / "lang" / "en_us.snbt").write_text(
            "{\n"
            '\tchapter.1B1B1B1B1B1B1B1B.title: "One"\n'
            '\tquest.1C1C1C1C1C1C1C1C.title: "Alpha"\n'
            '\tquest.1D1D1D1D1D1D1D1D.title: "Beta"\n'
            "}\n"
        )
        return book

    def quest(qid: str, x: float, y: float, deps: str = "") -> str:
        d = f"\t\t\tdependencies: [{deps}]\n" if deps else ""
        return (
            f'\t\t{{\n{d}\t\t\tid: "{qid}"\n\t\t\ttasks: [{{\n'
            f'\t\t\t\t\tid: "{qid[:8]}0000AAAA1111"\n'
            '\t\t\t\t\ttype: "checkmark"\n\t\t\t}}]\n'
            f"\t\t\tx: {x:.1f}d\n\t\t\ty: {y:.1f}d\n\t\t}}\n"
        )

    # L9: a dependency line that runs under an unrelated quest
    book = synth(
        "lay-under",
        quest("1C1C1C1C1C1C1C1C", 0.0, 0.0)  # target at the left
        + quest("1D1D1D1D1D1D1D1D", 5.0, 0.0)  # bystander in the middle
        + quest("2A2A2A2A2A2A2A2A", 10.0, 0.0, '"1C1C1C1C1C1C1C1C"'),
    )
    f = layout_check.findings(book)
    check(
        "L9 flags a dependency line passing under an unrelated quest",
        any(
            "(L9)" in x and "2A2A2A2A2A2A2A2A" in x and "1C1C1C1C1C1C1C1C" in x
            for x in f
        ),
        "\n".join(f),
    )

    # L10: a prerequisite another dependency already implies
    book = synth(
        "lay-redundant",
        quest("1C1C1C1C1C1C1C1C", 0.0, 0.0)
        + quest("1D1D1D1D1D1D1D1D", 1.0, 0.0, '"1C1C1C1C1C1C1C1C"')
        + quest(
            "2A2A2A2A2A2A2A2A",
            2.0,
            0.0,
            '"1C1C1C1C1C1C1C1C" "1D1D1D1D1D1D1D1D"',
        ),
    )
    f = layout_check.findings(book)
    check(
        "L10 flags a redundant dependency",
        any("(L10)" in x and "2A2A2A2A2A2A2A2A" in x for x in f),
        "\n".join(f),
    )
    check(
        "L10 names the implied edge, not the direct one",
        any("(L10)" in x and "1C1C1C1C1C1C1C1C" in x for x in f),
    )

    # ...and a clean chain produces neither
    book = synth(
        "lay-clean",
        quest("1C1C1C1C1C1C1C1C", 0.0, 0.0)
        + quest("1D1D1D1D1D1D1D1D", 1.0, 0.0, '"1C1C1C1C1C1C1C1C"')
        + quest("2A2A2A2A2A2A2A2A", 2.0, 0.0, '"1D1D1D1D1D1D1D1D"'),
    )
    f = layout_check.findings(book)
    check(
        "clean chain reports no L9/L10 findings",
        not [x for x in f if "(L9)" in x or "(L10)" in x],
        "\n".join(f),
    )

    # two nodes 0.5 apart with size 1.0 -> boxes intersect -> hard L1
    book = synth(
        "lay-overlap",
        quest("1C1C1C1C1C1C1C1C", 0.0, 0.0, '"1D1D1D1D1D1D1D1D"')
        + quest("1D1D1D1D1D1D1D1D", 0.5, 0.0),
    )
    f = layout_check.findings(book)
    check(
        "synthetic overlap is a hard L1 finding",
        any("(L1)" in x for x in f),
        "\n".join(f),
    )
    check(
        "overlap finding names both ids",
        any("1C1C1C1C1C1C1C1C" in x and "1D1D1D1D1D1D1D1D" in x for x in f),
    )
    out, _err = call(
        lambda argv: layout_check.main(argv),
        ["layout_check.py", str(book)],
        expect=1,
    )
    check("layout_check exits 1 on a hard finding", "1 hard finding" in out)

    # --max-overlaps 1 tolerates the pair
    f = layout_check.findings(book, max_overlaps=1)
    check(
        "--max-overlaps demotes the tolerated pair",
        not [x for x in f if not x.startswith("WARN ")],
        "\n".join(f),
    )

    # exact same coordinates -> stacked L2
    book = synth(
        "lay-stacked",
        quest("1C1C1C1C1C1C1C1C", 0.0, 0.0, '"1D1D1D1D1D1D1D1D"')
        + quest("1D1D1D1D1D1D1D1D", 0.0, 0.0),
    )
    f = layout_check.findings(book)
    check(
        "stacked pair is a hard L2 finding", any("(L2)" in x for x in f), "\n".join(f)
    )

    # a lone node far off the chain -> out of bounds L3
    book = synth(
        "lay-oob",
        quest("1C1C1C1C1C1C1C1C", 0.0, 0.0)
        + quest("1D1D1D1D1D1D1D1D", 0.0, 0.0, '"1C1C1C1C1C1C1C1C"')
        + quest("2A2A2A2A2A2A2A2A", 100.0, 100.0),
    )
    f = layout_check.findings(book)
    check(
        "far-off node is a hard L3 finding", any("(L3)" in x for x in f), "\n".join(f)
    )

    # a decorative image parked far from the chain -> L8 warning
    book = synth(
        "lay-image",
        quest("1C1C1C1C1C1C1C1C", 0.0, 0.0, '"1D1D1D1D1D1D1D1D"')
        + quest("1D1D1D1D1D1D1D1D", 1.0, 0.0),
    )
    ch = book / "chapters" / "one.snbt"
    ch.write_text(
        ch.read_text().replace(
            "\tquests: [",
            "\timages: [\n"
            "\t\t{\n"
            '\t\t\tid: "2B2B2B2B2B2B2B2B"\n'
            '\t\t\timage: "pack:textures/panel.png"\n'
            "\t\t\tx: 500.0d\n"
            "\t\t\ty: 500.0d\n"
            "\t\t\twidth: 3.0d\n"
            "\t\t\theight: 3.0d\n"
            "\t\t}\n"
            "\t]\n"
            "\tquests: [",
        )
    )
    f = layout_check.findings(book)
    check(
        "far-off decorative image is an L8 warning",
        any("(L8)" in x for x in f),
        "\n".join(f),
    )
    check(
        "L8 is a warning, not a hard finding",
        all(x.startswith("WARN ") for x in f if "(L8)" in x),
        "\n".join(f),
    )


def test_restamp() -> None:
    print("restamp_book")
    donor = donor_book("restamp-src")
    a = TMP / "restamp-a"
    a2 = TMP / "restamp-a2"
    b = TMP / "restamp-b"
    restamp_book.restamp_book(donor, a, "mod-a")
    restamp_book.restamp_book(donor, a2, "mod-a")
    restamp_book.restamp_book(donor, b, "mod-b")
    check("same seed -> identical trees", tree(a) == tree(a2))
    check("different seed -> different ids", tree(a) != tree(b))
    a_chapter = next((a / "chapters").glob("*.snbt")).read_text()
    check(
        "restamped chapter ids loadable",
        not ftb_ids.find_unloadable(a_chapter),
        a_chapter[:200],
    )
    check("original ids are gone", CH not in a_chapter and EXTERNAL not in a_chapter)
    a_lang = (a / "lang" / "en_us.snbt").read_text()
    check("lang keys remapped with the ids", CH not in a_lang and ".title:" in a_lang)
    groups = (a / "chapter_groups.snbt").read_text()
    check("group ids remapped", G not in groups and 'id: "' in groups)


def test_resolver() -> None:
    print("missing_item_resolver")
    import missing_item_resolver

    book = TMP / "resolver"
    (book / "chapters").mkdir(parents=True)
    (book / "lang").mkdir()
    (book / "chapters" / "resolver.snbt").write_text(
        '{\n\tfilename: "resolver"\n\tid: "1A1A1A1A1A1A1A1A"\n\tquests: [\n'
        '\t\t{\n\t\t\tid: "1B1B1B1B1B1B1B1B"\n\t\t\ttasks: [{\n'
        '\t\t\t\t\tid: "1C1C1C1C1C1C1C1C"\n'
        '\t\t\t\t\titem: { components: { "ftbquests:missing_item": "minecraft:stone" }, count: 5 }\n'
        '\t\t\t\t\ttype: "item"\n\t\t\t\t}]\n\t\t}\n\t]\n}\n'
    )
    mods = TMP / "resolver-mods"
    mods.mkdir(exist_ok=True)

    call(missing_item_resolver.main, ["missing_item_resolver.py", str(book), str(mods)])

    after = (book / "chapters" / "resolver.snbt").read_text()
    check("placeholder rewritten", "ftbquests:missing_item" not in after, after[:300])
    check("target id kept", 'id: "minecraft:stone"' in after)
    check("count preserved", "count: 5" in after, after[:300])


def test_module_restamp() -> None:
    print("restamp --module (computed)")
    import restamp_book
    import snbtio

    import questenv  # noqa: F401

    sys.path.insert(0, questenv.fuq_tools_dir())
    import qid

    donor = donor_book("restamp-mod")
    out_a, out_b = TMP / "rm-a", TMP / "rm-b"
    call(
        restamp_book.main,
        ["restamp_book.py", str(donor), "--module", "0x70", "--out", str(out_a)],
    )
    call(
        restamp_book.main,
        ["restamp_book.py", str(donor), "--module", "112", "--out", str(out_b)],
    )
    a = tree(out_a)
    check(
        "computed restamp is reproducible (0x70 == decimal 112)",
        a == tree(out_b),
        "\n".join(
            sorted(
                k
                for k in a.keys() | tree(out_b).keys()
                if a.get(k) != tree(out_b).get(k)
            )
        ),
    )

    chapter, _nl = snbtio.read_file(out_a / "chapters" / "mod_chapter.snbt")
    check(
        "chapter id computed from module + file order",
        chapter["id"] == qid.qid(0x70, 1, "chapter", 0, 1),
        str(chapter["id"]),
    )
    table_file = out_a / "reward_tables" / "common_crate.snbt"
    if table_file.exists():
        table, _nl = snbtio.read_file(table_file)
        check(
            "reward table id computed module-wide",
            table["id"] == qid.qid(0x70, 0, "reward_table", 0, 1),
            str(table["id"]),
        )
        check(
            "chapter table_id long follows the restamped table",
            int(chapter["quests"][0]["rewards"][0]["table_id"].value)
            == qid.to_long(str(table["id"])),
            str(chapter["quests"][0]["rewards"][0].get("table_id")),
        )
    lang, _nl = snbtio.read_file(out_a / "lang" / "en_us.snbt")
    check(
        "lang keys re-keyed to the computed ids",
        f"chapter.{chapter['id']}.title" in lang,
        str(list(lang)[:4]),
    )
    # the seeded path is untouched and still works
    out_c = TMP / "rm-c"
    call(
        restamp_book.main,
        ["restamp_book.py", str(donor), "--seed", "k", "--out", str(out_c)],
    )
    check("seeded restamp still runs", (out_c / "chapters").is_dir())


def test_manifest() -> None:
    print("item manifests (FUQ scheme)")
    import manifest

    mods = TMP / "manifest-mods"
    mods.mkdir(parents=True, exist_ok=True)
    jar = mods / "fakemod.jar"
    with zipfile.ZipFile(jar, "w") as zf:
        zf.writestr(
            "assets/fakemod/lang/en_us.json",
            json.dumps(
                {
                    "item.fakemod.doodad": "Doodad",
                    "item.fakemod.doodad.desc": "tooltip — not an item",
                    "item.mekanismtools.bronze_shield.black": "trap",
                }
            ),
        )
    out = TMP / "fakemod-items.json"
    manifest.build(mods, out)
    ids = manifest.load(out)
    check(
        "manifest contains the jar's item",
        "fakemod:doodad" in ids,
        str(sorted(ids))[:200],
    )
    check("vanilla ids come from the committed snapshot", "minecraft:stone" in ids)
    check(
        "dotted tooltip keys do not become phantom items",
        "fakemod:doodad.desc" not in ids and "fakemod:doodad.black" not in ids,
        str(sorted(ids))[:200],
    )
    # byte-reproducible rebuild
    out2 = TMP / "fakemod-items-2.json"
    manifest.build(mods, out2)
    check(
        "manifest rebuild is byte-reproducible",
        out.read_bytes() == out2.read_bytes(),
    )


def test_derive() -> None:
    print("derive generator (recipe graph)")
    import derive_donor
    import snbtio

    import questenv  # noqa: F401

    sys.path.insert(0, questenv.fuq_tools_dir())
    import qid

    mods = TMP / "derive-mods"
    mods.mkdir(parents=True, exist_ok=True)
    jar = mods / "testmod.jar"
    with zipfile.ZipFile(jar, "w") as zf:
        zf.writestr(
            "data/testmod/recipes/brick.json",
            json.dumps(
                {
                    "type": "minecraft:crafting",
                    "result": {"id": "testmod:brick"},
                    "ingredients": {"x": "minecraft:clay_ball"},
                }
            ),
        )
        zf.writestr(
            "data/testmod/recipes/block.json",
            json.dumps(
                {
                    "type": "minecraft:crafting",
                    "result": {"id": "testmod:block"},
                    "ingredients": {"x": "testmod:brick"},
                }
            ),
        )
        zf.writestr(
            "assets/testmod/lang/en_us.json",
            json.dumps(
                {"item.testmod.brick": "Brick", "item.testmod.block": "Brick Block"}
            ),
        )
    out = TMP / "derive-out"
    call(
        derive_donor.main,
        [
            "derive_donor.py",
            str(mods),
            "--mod",
            "testmod",
            "--module",
            "0x70",
            "-o",
            str(out),
        ],
    )
    chapter_path = out / "chapters" / "testmod.snbt"
    check("derived chapter written", chapter_path.exists())
    data, _nl = snbtio.read_file(chapter_path)
    check(
        "derived ids are computed (module 0x70, chapter 1)",
        data["id"] == qid.qid(0x70, 1, "chapter", 0, 1),
        str(data["id"]),
    )
    check(
        "derived chapter carries quests with dependencies",
        isinstance(data.get("quests"), list) and len(data["quests"]) >= 2,
        str(len(data.get("quests", []))),
    )
    lang, _nl = snbtio.read_file(out / "lang" / "en_us.snbt")
    check(
        "chapter title migrated to lang",
        f"chapter.{data['id']}.title" in lang,
        str(list(lang)[:5]),
    )
    gid = data.get("group")
    check(
        "group title in lang (R18)",
        isinstance(gid, str) and f"chapter_group.{gid}.title" in lang,
        str(gid),
    )
    import snbt_lint

    findings = snbt_lint.lint(out)
    check(
        "derived book lints hard-free",
        not [f for f in findings if not f.startswith("WARN ")],
        "\n".join(findings),
    )
    # analyse mode writes nothing
    out2 = TMP / "derive-analyse"
    out2.mkdir()
    out_a, _e = call(
        derive_donor.main,
        [
            "derive_donor.py",
            str(mods),
            "--mod",
            "testmod",
            "--analyse",
            "-o",
            str(out2),
        ],
    )
    check(
        "analyse mode prints the graph, writes nothing",
        "recipes" in out_a and not list(out2.rglob("*.snbt")),
        out_a[:200],
    )


def test_relayout() -> None:
    print("layout_fix (spaghetti prevention)")
    import layout_fix
    import snbtio

    def synth(name: str, quests: str) -> Path:
        book = TMP / name
        (book / "chapters").mkdir(parents=True, exist_ok=True)
        (book / "lang").mkdir(exist_ok=True)
        (book / "chapters" / "one.snbt").write_text(
            '{\n\tfilename: "one"\n\tid: "1B1B1B1B1B1B1B1B"\n\tquests: [\n'
            + quests
            + "\t]\n}\n"
        )
        return book

    def quest(qid: str, x: float, y: float, deps: str = "") -> str:
        d = f"\t\t\tdependencies: [{deps}]\n" if deps else ""
        return (
            f'\t\t{{\n{d}\t\t\tid: "{qid}"\n\t\t\ttasks: [{{\n'
            f'\t\t\t\t\tid: "{qid[:8]}0000AAAA1111"\n'
            '\t\t\t\t\ttype: "checkmark"\n\t\t\t}]\n'
            f"\t\t\tx: {x:.1f}d\n\t\t\ty: {y:.1f}d\n\t\t}}\n"
        )

    # hub-and-spoke: a hub on the far left, eight dependants on the right —
    # every edge crosses the middle of the chapter
    hub = "1C1C1C1C1C1C1C1C"
    spoke_quests = "".join(
        quest(f"{i:02X}AAAA1111BBBB22", 4.0, float(i), f'"{hub}"') for i in range(1, 9)
    )
    book = synth("fix-spaghetti", quest(hub, 0.0, 0.0) + spoke_quests)
    before = layout_check.findings(book)
    n_before = len([f for f in before if "(L9)" in f or "(L5)" in f])

    out, _e = call(layout_fix.main, ["layout_fix.py", str(book)], expect=0)
    check(
        "relayout reports the moved quests",
        "moved" in out and "tier(s)" in out,
        out[:200],
    )
    after = layout_check.findings(book)
    n_after = len([f for f in after if "(L9)" in f or "(L5)" in f])
    check(
        f"spaghetti collapses under relayout ({n_before} -> {n_after} line findings)",
        n_before > 0 and n_after == 0,
        "\n".join(after),
    )

    # the graph itself is untouched: same ids, same deps, only x/y moved
    data, _nl = snbtio.read_file(book / "chapters" / "one.snbt")
    ids = [q["id"] for q in data["quests"]]
    deps = [str(d) for q in data["quests"] for d in q.get("dependencies", [])]
    check("relayout keeps every quest id", len(ids) == 9 and hub in ids)
    check("relayout keeps every dependency", len(deps) == 8 and deps.count(hub) == 8)
    check(
        "relayout produces tiered columns (hub tier 0, spokes tier 1)",
        layout_fix.tiers_of(data["quests"])[hub] == 0
        and all(
            layout_fix.tiers_of(data["quests"])[q["id"]] == 1
            for q in data["quests"]
            if q["id"] != hub
        ),
    )

    # a chain laid out as a tangle straightens into one tier per link
    chain = (
        quest("21AAAA000000010000", 5.0, 0.0)
        + quest("21AAAA000000020000", 0.0, 3.0, '"21AAAA000000010000"')
        + quest("21AAAA000000030000", 2.0, 3.0, '"21AAAA000000020000"')
        + quest("21AAAA000000040000", 1.0, 7.0, '"21AAAA000000030000"')
    )
    book2 = synth("fix-chain", chain)
    _o2 = call(layout_fix.main, ["layout_fix.py", str(book2)], expect=0)
    data2, _nl = snbtio.read_file(book2 / "chapters" / "one.snbt")
    xs = sorted(q["x"].value for q in data2["quests"])
    check(
        "a chain becomes four ordered columns",
        xs == [0.0, 1.5, 3.0, 4.5],
        str(xs),
    )

    # determinism + idempotence: a second run moves nothing and changes no bytes
    bytes_first = (book / "chapters" / "one.snbt").read_bytes()
    _o3 = call(layout_fix.main, ["layout_fix.py", str(book)], expect=1)
    check(
        "relayout is idempotent (second run exits 1: nothing to do)",
        (book / "chapters" / "one.snbt").read_bytes() == bytes_first,
    )

    # hidden dependency lines are skipped by design
    hidden = synth("fix-hidden", quest(hub, 0.0, 0.0))
    hpath = hidden / "chapters" / "one.snbt"
    hpath.write_text(
        hpath.read_text().replace(
            '\tfilename: "one"',
            '\tfilename: "one"\n\tdefault_hide_dependency_lines: true',
        )
    )
    _o4, _e4 = call(layout_fix.main, ["layout_fix.py", str(hidden)], expect=1)
    check(
        "chapters with hidden dependency lines are skipped",
        "skipped" in _o4,
        _o4[:200],
    )


def test_testbed_gate() -> None:
    print("testbed gate (setup validation)")
    import testbed_gate

    book = donor_book("gate")
    # no testbed on this machine: the gate must say so cleanly, not crash
    _out, err = call(
        testbed_gate.main,
        ["testbed_gate.py", str(book), str(book)],
        expect=None,
        env={"QUESTGEN_SKIP_LIVE_CHECK": "1"},
    )
    check(
        "gate reports a missing testbed setup",
        "testbed is not set up" in err or "EULA" in err,
        err[-300:],
    )
    book_dir = TMP / "gate-nobook"
    book_dir.mkdir()
    _out2, err2 = call(
        testbed_gate.main,
        ["testbed_gate.py", str(book_dir), str(book_dir)],
        expect=None,
    )
    check("gate refuses a book with no chapters/", "chapters/" in err2, err2[-200:])


def test_cli() -> None:
    print("CLI subprocess smoke (2)")
    donor = donor_book("cli-donor")
    proc = run([str(SCRIPTS / "ftb_ids.py"), "check", str(donor)])
    check("ftb_ids check CLI reports no unloadable ids", "0 unloadable" in proc.stdout)
    overlap = TMP / "lay-overlap"  # built by test_layout; guarded for tier runs
    if overlap.is_dir():
        proc = run([str(SCRIPTS / "layout_check.py"), str(overlap)], expect=1)
        check("layout_check CLI exits 1 with a hard finding", "(L1)" in proc.stdout)
    else:
        check(
            "layout_check CLI exits 1 with a hard finding", False, "lay-overlap missing"
        )


def test_verify_shape() -> None:
    print("verify_load mapping")
    import verify_load

    book = host_book("verify/instance/minecraft/config/ftbquests/quests")
    disk = verify_load.disk_chapters(book)
    check("disk chapter discovered by filename", "welcome" in disk)
    check("disk id parsed", disk["welcome"]["id"] == "1B1B1B1B1B1B1B1B")
    check("disk title from lang", disk["welcome"]["title"] == "Welcome")
    live = verify_load.live_chapters(
        {
            "chapterGroups": [
                {
                    "id": "1A1A1A1A1A1A1A1A",
                    "title": "GETTING STARTED",
                    "chapters": [
                        {
                            "id": "1B1B1B1B1B1B1B1B",
                            "title": "Welcome",
                            "filename": "welcome",
                            "quests": [{}],
                        }
                    ],
                }
            ]
        }
    )
    check(
        "live chapter joined on filename", live["welcome"]["id"] == "1B1B1B1B1B1B1B1B"
    )
    check("live title kept", live["welcome"]["title"] == "Welcome")

    # line-endings gate (the old normalize_newlines.py, folded in)
    out, _ = call(
        verify_load.main,
        ["verify_load.py", str(book.parent.parent.parent), "--check-endings"],
    )
    check("CRLF book reports consistent endings", "consistent" in out, out)
    mixed_book = host_book("verify-mixed/minecraft/config/ftbquests/quests")
    lang = mixed_book / "lang" / "en_us.snbt"
    lang.write_bytes(
        lang.read_bytes().replace(b"\r\n", b"\n")
    )  # simulate an LF rewrite
    out, _ = call(
        verify_load.main,
        ["verify_load.py", str(mixed_book.parent.parent.parent), "--check-endings"],
        expect=1,
    )
    check(
        "mixed book exits 1 with the mixed file named",
        "MIXED" in out and "en_us.snbt" in out,
        out,
    )


# --- contract tier ----------------------------------------------------------


def test_prep_shim() -> None:
    print("prep_donor shim (deprecated)")
    import prep_donor

    donor = donor_book("shim-donor")
    out = TMP / "prepped"
    out_str, err_str = call(
        prep_donor.main,
        [
            "prep_donor.py",
            str(donor),
            str(out),
            "--title",
            "Fixture Mod",
            "--group-title",
            "FIXTURE MOD",
            "--seed",
            "selftest",
        ],
        env={"TMPDIR": str(TMP)},
    )
    chapter = next((out / "chapters").glob("*.snbt")).read_text()
    lang = (out / "lang" / "en_us.snbt").read_text()

    check("chapter ids are loadable", not ftb_ids.find_unloadable(chapter))
    check("no table_id survives", "table_id:" not in chapter)
    check("no donor.json written", not (out / "donor.json").exists())
    check("deprecation note printed", "deprecated" in err_str)
    check("choice reward removed", "loot_rewards_removed: 1" in out_str, out_str)
    check("external dependency dropped", "external_deps_dropped: 1" in out_str, out_str)
    check("external dep id gone", EXTERNAL not in chapter)
    check("images stripped", "images:" not in chapter)
    check("filename rewritten", 'filename: "fixture_mod_progression"' in chapter)
    check("3 quests kept", "quests=3 " in out_str, out_str)
    check("lang has the group title", "FIXTURE MOD" in lang)
    check("lang has no external quest key", EXTERNAL not in lang)

    out2 = TMP / "prepped2"
    out2_str, _ = call(
        prep_donor.main,
        [
            "prep_donor.py",
            str(donor),
            str(out2),
            "--title",
            "Fixture Mod",
            "--seed",
            "selftest",
        ],
        env={"TMPDIR": str(TMP)},
    )
    check(
        "deterministic with --seed",
        chapter_id_of(out2_str) == chapter_id_of(out_str)
        and bool(chapter_id_of(out_str)),
        out_str + "\n" + out2_str,
    )
    check(
        "prepped donor lints hard-free",
        not [f for f in snbt_lint.lint(out) if not f.startswith("WARN ")],
    )


def merge_raw(
    host: Path,
    donor: Path,
    seed: str = "merge",
    expect: int | None = 0,
    group_title: str = "FIXTURE MOD",
):
    return call(
        merge_book.main,
        [
            "merge_book.py",
            str(host),
            str(donor),
            "--title",
            "Fixture Mod",
            "--group-title",
            group_title,
            "--seed",
            seed,
        ],
        expect=expect,
        env={"TMPDIR": str(TMP), "QUESTGEN_SKIP_LIVE_CHECK": "1"},
    )


def test_merge_one_command() -> None:
    print("merge_book --chapter (one command)")
    host = host_book()
    donor = donor_book("merge-donor")
    data_before = (host / "data.snbt").read_bytes()

    # dry run writes nothing
    before = tree(host)
    call(
        merge_book.main,
        [
            "merge_book.py",
            str(host),
            str(donor),
            "--title",
            "Fixture Mod",
            "--group-title",
            "FIXTURE MOD",
            "--seed",
            "merge",
            "--dry-run",
        ],
        env={"TMPDIR": str(TMP), "QUESTGEN_SKIP_LIVE_CHECK": "1"},
    )
    check("dry-run writes nothing", tree(host) == before, "")
    check("no donor dir left behind (dry-run)", not list(TMP.glob("questgen-merge-*")))

    out_str, err_str = merge_raw(host, donor)
    check("no donor dir left behind", not list(TMP.glob("questgen-merge-*")))
    check("provenance printed, not written", "source_book:" in out_str)
    check(
        "layout warnings reported by the gate",
        "layout:" in out_str,
        out_str[-400:],
    )

    groups = (host / "chapter_groups.snbt").read_bytes()
    check(
        "CRLF preserved in chapter_groups", b"\r\n" in groups and b"\n\t\t{" in groups
    )
    check("new group appended", groups.count(b"id:") == 2)
    check(
        "group entries in canonical form",
        b'{ id: "' not in groups and groups.count(b"id:") == 2,
        groups.decode(),
    )
    lang = (host / "lang" / "en_us.snbt").read_bytes()
    check("CRLF preserved in lang", b"\r\n" in lang)
    check("lang got the chapter title", b"Fixture Mod" in lang)
    check("data.snbt untouched", (host / "data.snbt").read_bytes() == data_before)

    added = host / "chapters" / "fixture_mod_progression.snbt"
    check("chapter copied", added.exists())
    check("copied chapter uses host CRLF", b"\r\n" in added.read_bytes())
    check(
        "order_index bumped past the host's",
        "order_index: 1" in added.read_text().replace("\r\n", "\n"),
        added.read_text()[:200],
    )
    check(
        "merged book lints hard-free",
        not [f for f in snbt_lint.lint(host) if not f.startswith("WARN ")],
        "\n".join(snbt_lint.lint(host)),
    )

    # merging the same donor again with the same seed must be refused (id collision)
    _, err_str = merge_raw(host, donor, expect=1)
    check("re-merge refused on id collision", "collision" in err_str)

    # a donor with a dangling table_id must be refused before any copy:
    # prepare with --keep-loot (the table_id reward survives), give the mini
    # donor its matching reward table so the donor itself lints clean, and
    # let the TARGET-side check refuse it
    import prep_donor

    bad = TMP / "bad-donor"
    bad_out, _ = call(
        prep_donor.main,
        [
            "prep_donor.py",
            str(donor_book("shim-bad-donor")),
            str(bad),
            "--title",
            "Fixture Mod",
            "--seed",
            "bad-donor",
            "--filename",
            "bad_progression",
            "--keep-loot",
        ],
        expect=1,
        env={"TMPDIR": str(TMP)},
    )
    check(
        "keep-loot donor flagged before its table is copied in",
        "(R8)" in bad_out,
        bad_out,
    )
    (bad / "reward_tables").mkdir(exist_ok=True)
    shutil.copy2(
        donor / "reward_tables" / "common_crate.snbt",
        bad / "reward_tables" / "common_crate.snbt",
    )
    check(
        "keep-loot kept the table_id reward",
        "table_id:" in next((bad / "chapters").glob("*.snbt")).read_text(),
    )
    _, err_str = call(
        merge_book.main,
        ["merge_book.py", str(host), str(bad), "--only", "bad_progression"],
        expect=1,
        env={"TMPDIR": str(TMP), "QUESTGEN_SKIP_LIVE_CHECK": "1"},
    )
    check("dangling table_id refused before copy", "reward tables" in err_str)


def test_determinism() -> None:
    print("determinism double-run")
    donor = donor_book("det-donor")
    frozen = "2031-02-03T04:05:06"
    trees = []
    for name in ("det1", "det2"):
        book = host_book(f"{name}/minecraft/config/ftbquests/quests")
        call(
            merge_book.main,
            [
                "merge_book.py",
                str(book),
                str(donor),
                "--title",
                "Fixture Mod",
                "--group-title",
                "FIXTURE MOD",
                "--seed",
                "det",
            ],
            env={
                "TMPDIR": str(TMP),
                "QUESTGEN_NOW": frozen,
                "QUESTGEN_SKIP_LIVE_CHECK": "1",
            },
        )
        trees.append(tree(book.parent.parent))
    check(
        "same seed + QUESTGEN_NOW -> identical trees",
        trees[0] == trees[1],
        "\n".join(sorted(set(trees[0]) ^ set(trees[1]))),
    )
    check(
        "QUESTGEN_NOW honoured in the backup dir name",
        any("quests.pre-merge-20310203-040506" in key for key in trees[0]),
        "\n".join(sorted(trees[0])),
    )


def test_golden() -> None:
    print("golden snapshot")
    golden = TESTS / "golden" / "merged"
    if not golden.is_dir():
        check("golden snapshot exists", False, str(golden))
        return
    book = host_book("golden/minecraft/config/ftbquests/quests")
    call(
        merge_book.main,
        [
            "merge_book.py",
            str(book),
            str(donor_book("golden-donor")),
            "--title",
            "Fixture Mod",
            "--group-title",
            "FIXTURE MOD",
            "--seed",
            "golden",
        ],
        env={"TMPDIR": str(TMP), "QUESTGEN_SKIP_LIVE_CHECK": "1"},
    )
    expected = {
        p.relative_to(golden).as_posix(): p.read_bytes()
        for p in sorted(golden.rglob("*"))
        if p.is_file()
    }
    actual = tree(book)
    check(
        "merged book matches the golden snapshot byte-for-byte",
        actual == expected,
        "\n".join(
            sorted(
                {f"missing: {k}" for k in expected.keys() - actual.keys()}
                | {f"extra: {k}" for k in actual.keys() - expected.keys()}
                | {
                    f"changed: {k}"
                    for k in expected.keys() & actual.keys()
                    if expected[k] != actual[k]
                }
            )
        ),
    )


# --- integration tier (opt-in) ----------------------------------------------


def test_integration() -> None:
    print("integration (real AutoQuestGen)")
    mods = os.environ.get("QUESTGEN_INTEGRATION_MODS")
    aag = os.environ.get("QUESTGEN_AAG") or SCRIPTS.parent / "work" / "AutoQuestGen"
    venv = aag / ".venv" / "bin" / "python"
    if not mods or not Path(mods).is_dir() or not venv.exists():
        print("  skip: set QUESTGEN_INTEGRATION_MODS=<1-jar mods dir> and provide")
        print("        an AutoQuestGen checkout with .venv (QUESTGEN_AAG or work/)")
        return
    out = TMP / "integration-out"
    proc = run(
        [
            str(SCRIPTS / "generate_book.sh"),
            str(
                Path(mods).parent
                if (Path(mods) / "mods").is_dir()
                else Path(mods).parent
            ),
            str(out),
            "",
            "--scope",
            "selected",
        ],
        env={"QUESTGEN_AAG": str(aag)},
    )
    check(
        "integration generate produced a book",
        (out / "chapters").is_dir(),
        proc.stdout[-500:],
    )
    book = host_book("integration/instance/minecraft/config/ftbquests/quests")
    call(
        merge_book.main,
        [
            "merge_book.py",
            str(book),
            str(out),
            "--title",
            ".",
            "--seed",
            "integration",
        ],
        expect=None,
        env={"TMPDIR": str(TMP), "QUESTGEN_SKIP_LIVE_CHECK": "1"},
    )
    check(
        "integration merged book lints hard-free",
        not [f for f in snbt_lint.lint(book) if not f.startswith("WARN ")],
    )


# --- runner -----------------------------------------------------------------


def test_balance() -> None:
    print("balance_report")
    import balance_report

    book = TMP / "balance"
    (book / "chapters").mkdir(parents=True)
    (book / "lang").mkdir()
    (book / "reward_tables").mkdir()
    quests = []
    for i in range(4):
        quests.append(
            f'\t\t{{\n\t\t\tid: "1C1C1C1C1C1C1C1{i}"\n\t\t\trewards: [{{\n'
            f'\t\t\t\t\tid: "2D2D2D2D2D2D2D2{i}"\n\t\t\t\t\ttype: "xp"\n'
            f"\t\t\t\t\txp: 100\n\t\t\t\t}}]\n\t\t\ttasks: [{{\n"
            f'\t\t\t\t\tid: "3E3E3E3E3E3E3E3{i}"\n\t\t\t\t\ttype: "checkmark"\n'
            f"\t\t\t\t}}]\n\t\t\tx: {i}.0d\n\t\t\ty: 0.0d\n\t\t}}\n"
        )
    # outlier quest: 12x median xp, a stack-scale item reward, and an item
    # TASK that must not be counted as a reward
    quests.append(
        '\t\t{\n\t\t\tid: "1C1C1C1C1C1C1C15"\n\t\t\trewards: [{\n'
        '\t\t\t\t\tid: "2D2D2D2D2D2D2D25"\n\t\t\t\t\ttype: "xp"\n'
        "\t\t\t\t\txp: 1200\n\t\t\t\t}\n\t\t\t\t{\n"
        '\t\t\t\t\tid: "2F2F2F2F2F2F2F25"\n'
        '\t\t\t\t\titem: { id: "minecraft:diamond" }\n'
        '\t\t\t\t\ttype: "item"\n\t\t\t\t\tcount: 80\n\t\t\t\t}]\n'
        '\t\t\ttasks: [{\n\t\t\t\t\tid: "3E3E3E3E3E3E3E35"\n'
        '\t\t\t\t\titem: "minecraft:stone"\n\t\t\t\t\ttype: "item"\n'
        "\t\t\t\t}}]\n\t\t\tx: 4.0d\n\t\t\ty: 0.0d\n\t\t}\n"
    )
    (book / "chapters" / "one.snbt").write_text(
        '{\n\tfilename: "one"\n\tid: "1B1B1B1B1B1B1B1B"\n\torder_index: 0\n'
        "\tquests: [\n" + "".join(quests) + "\t]\n}\n"
    )
    (book / "lang" / "en_us.snbt").write_text(
        "{\n"
        '\tchapter.1B1B1B1B1B1B1B1B.title: "One"\n'
        '\tquest.1C1C1C1C1C1C1C15.title: "Jackpot"\n'
        "}\n"
    )
    (book / "reward_tables" / "stash_crate.snbt").write_text(
        '{\n\tid: "2297E2492DE046DA"\n\tloot_size: 1\n\tempty_weight: 30\n'
        '\trewards: [{\n\t\t\titem: { id: "minecraft:diamond" }\n'
        "\t\t\tcount: 2\n\t\t\tweight: 10\n\t\t}]\n}\n"
    )

    rep = balance_report.report(book)
    check("5 quests counted", rep["summary"]["quests"] == 5, str(rep["summary"]))
    check(
        "item task not counted as a reward",
        rep["summary"]["item_rewards"] == 1,
        str(rep["summary"]),
    )
    check(
        "xp outlier flagged",
        any(f["kind"] == "xp outlier" for f in rep["flags"]),
        str(rep["flags"]),
    )
    check(
        "stack-scale item flagged",
        any(f["kind"] == "item outlier" for f in rep["flags"]),
        str(rep["flags"]),
    )
    check(
        "stingy table flagged",
        any(f["kind"] == "stingy table" for f in rep["flags"]),
        str(rep["flags"]),
    )

    out, _err = call(
        lambda argv: balance_report.main(argv),
        ["balance_report.py", str(book)],
    )
    check("CLI exit 0 with 3 flags", out.count("FLAG") == 3, out)
    check("flag names the quest title", "Jackpot" in out, out)
    jout, _ = call(
        lambda argv: balance_report.main(argv),
        ["balance_report.py", str(book), "--json"],
    )
    check("JSON report parses", len(json.loads(jout)["flags"]) == 3, jout[:200])


TIERS: dict[str, list] = {
    "unit": [
        test_ids,
        test_qid,
        test_lint_table,
        test_upconvert,
        test_resolver,
        test_layout,
        test_relayout,
        test_balance,
        test_cli,
        test_restamp,
        test_module_restamp,
        test_manifest,
        test_derive,
        test_testbed_gate,
        test_verify_shape,
    ],
    "contract": [test_prep_shim, test_merge_one_command, test_determinism, test_golden],
    "integration": [test_integration],
}
# the two subprocess CLI tests close the unit tier (they are the only
# subprocess-bound tests, per the plan)


def main(argv: list[str] | None = None) -> int:
    global VERBOSE, KEEP, TMP
    ap = argparse.ArgumentParser(description="questgen self-test")
    ap.add_argument(
        "--tier",
        default="unit,contract",
        help="comma list: unit, contract, integration, or 'all' (default unit+contract)",
    )
    ap.add_argument("-v", "--verbose", action="store_true", help="print passing checks")
    ap.add_argument("--json", action="store_true", help="machine-readable summary")
    ap.add_argument(
        "--keep", action="store_true", help="keep the temp tree for inspection"
    )
    args = ap.parse_args(argv)

    VERBOSE = args.verbose
    KEEP = args.keep
    tiers = (
        ["unit", "contract", "integration"]
        if args.tier == "all"
        else [t.strip() for t in args.tier.split(",")]
    )
    unknown = [t for t in tiers if t not in TIERS]
    if unknown:
        ap.error(f"unknown tier(s): {unknown}")

    tmp = Path(tempfile.mkdtemp(prefix="questgen-selftest-"))
    TMP = tmp

    _run_tests_quiet = args.json

    def run_tiers(quiet: bool) -> None:
        global VERBOSE
        start = time.perf_counter()
        for tier in tiers:
            t0 = time.perf_counter()
            if not quiet:
                print(f"== tier: {tier}")
            for fn in TIERS[tier]:
                try:
                    if quiet:
                        with contextlib.redirect_stdout(io.StringIO()):
                            fn()
                    else:
                        fn()
                except AssertionError as exc:
                    FAILED.append(fn.__name__)
                    print(f"  FAIL {fn.__name__}: {exc}")
                except Exception as exc:  # noqa: BLE001
                    FAILED.append(fn.__name__)
                    print(f"  FAIL {fn.__name__}: {exc!r}")
            TIMINGS.append(
                {"tier": tier, "seconds": round(time.perf_counter() - t0, 3)}
            )
        _ = start

    run_tiers(quiet=_run_tests_quiet)
    total = round(sum(t["seconds"] for t in TIMINGS), 3)

    if args.json:
        print(
            json.dumps(
                {
                    "passed": PASSED,
                    "failed": len(FAILED),
                    "failures": FAILED,
                    "timings": {
                        **{t["tier"]: t["seconds"] for t in TIMINGS},
                        "total": total,
                    },
                },
                indent=1,
            )
        )
    else:
        print()
        for t in TIMINGS:
            print(f"tier {t['tier']}: {t['seconds']}s")
        print(f"total: {total}s")
        print(f"\n{PASSED} passed, {len(FAILED)} failed")
        if FAILED:
            for name in FAILED:
                print(f"  - {name}")
    if KEEP:
        print(f"temp tree kept: {tmp}", file=sys.stderr)
    else:
        shutil.rmtree(tmp, ignore_errors=True)
    return 1 if FAILED else 0


if __name__ == "__main__":
    raise SystemExit(main())
