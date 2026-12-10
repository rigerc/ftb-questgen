"""Build the ftbquests-visual-mcp NeoForge bridge jar, launcher-neutral.

Run from an ftbquests-visual-mcp checkout. Env:
  QUESTGEN_MC_DIR      (required) the TARGET instance's game dir whose mods/ contain
                       the FTB Quests/Library/Teams/Architectury jars. Launcher-neutral:
                       Prism `<inst>/minecraft`, Trident `<inst>/build` (or persist/mods),
                       Modrinth `<profile>`, or any folder of jars.
  QUESTGEN_CACHE_ROOTS optional comma/colon-separated library-cache roots to search for
                       Minecraft/NeoForge/FML jars. Default chain: trident cache
                       (~/.cache/trident/libraries) then Prism
                       (~/.local/share/PrismLauncher/libraries).
  QUESTGEN_JAVAC       javac path (default: Prism's bundled JDK 21, else $JAVA_HOME/bin/javac)

The built jar is launcher-independent: build once, reuse in any NeoForge 1.21.1 install.
The SRG-remapped Minecraft client (needed for compilation) is produced by a launcher's
first NeoForge launch, not by a fresh cache — if missing, run NeoForge 1.21.1 once in any
launcher and retry.
Output: build/ftbquests-bridge-neoforge-1.21.1-<version>.jar
"""

from pathlib import Path
import json
import os
import shutil
import subprocess
import zipfile

project = Path.cwd()
mc_dir = os.environ.get("QUESTGEN_MC_DIR")
if not mc_dir:
    raise SystemExit(
        "set QUESTGEN_MC_DIR to the target instance's game dir (with mods/)"
    )
mc_dir = Path(mc_dir)
instance_mods = mc_dir / "mods"
if not instance_mods.is_dir():
    raise SystemExit(f"no mods/ under {mc_dir}")

roots = []
for raw in (os.environ.get("QUESTGEN_CACHE_ROOTS") or "").replace(":", ",").split(","):
    if raw.strip():
        roots.append(Path(raw.strip()).expanduser())
if not roots:
    roots = [
        Path.home() / ".cache/trident/libraries",
        Path.home() / ".local/share/PrismLauncher/libraries",
    ]
roots = [r for r in roots if r.is_dir()]
if not roots:
    raise SystemExit(
        "no library cache roots found; set QUESTGEN_CACHE_ROOTS (e.g. ~/.cache/trident/libraries)"
    )

bridge = project / "ftbquests-bridge"
if not bridge.is_dir():
    raise SystemExit("run this from the ftbquests-visual-mcp repo root")
properties = dict(
    line.split("=", 1)
    for line in (bridge / "gradle.properties").read_text(encoding="utf-8").splitlines()
    if "=" in line and not line.lstrip().startswith("#")
)
version = properties["mod_version"]


def rglob_any(rel: str, *preds, roots=roots):
    """Find the first jar under <root>/<rel> in any cache root matching all preds."""
    for root in roots:
        base = root / rel
        if not base.is_dir():
            continue
        cands = [p for p in sorted(base.rglob("*.jar")) if all(f(p) for f in preds)]
        if cands:
            return cands[-1]
    raise FileNotFoundError(
        f"{rel} with {[f.__doc__ or 'pred' for f in preds]} in {roots}"
    )


def _in(s):
    return lambda p: s in p.name or s in str(p)


def _name_in(s):
    return lambda p: s in p.name


required = [
    rglob_any("net/minecraft/client", _name_in("-srg.jar"), _in("1.21.1")),
    rglob_any("net/minecraft/client", _name_in("-extra.jar"), _in("1.21.1")),
    rglob_any("net/neoforged/neoforge", _name_in("client.jar")),
    rglob_any("net/neoforged/neoforge", _name_in("universal.jar")),
]
for pattern in ("ftb-quests*", "ftb-library*", "ftb-teams*", "architectury*"):
    matches = sorted(instance_mods.glob(pattern + ".jar")) or sorted(
        instance_mods.glob(pattern + ".jar.disabled")
    )
    if not matches:
        raise FileNotFoundError(f"{pattern} jar not found in {instance_mods}")
    required.append(matches[-1])

# manifest libraries from the NeoForge installer jar, resolved across all cache roots
installer = rglob_any("net/neoforged/neoforge", _name_in("-installer.jar"), _in("21.1"))
manifest_paths: list[str] = []
with zipfile.ZipFile(installer) as zf:
    for name in ("install_profile.json", "version.json", "install.json"):
        try:
            data = json.loads(zf.read(name))
        except KeyError:
            continue
        for lib in data.get("libraries", []):
            dl = (lib.get("downloads") or {}).get("artifact") or {}
            p = dl.get("path")
            if not p and dl.get("url"):
                url = dl["url"]
                for host in (
                    "https://libraries.minecraft.net/",
                    "https://repo1.maven.org/maven2/",
                ):
                    if url.startswith(host):
                        p = url[len(host) :]
                        break
            if isinstance(p, str) and p:
                manifest_paths.append(p)
        if manifest_paths:
            break

extra = []
seen = set(required)
for rel in dict.fromkeys(manifest_paths):
    for root in roots:
        p = root / rel
        if p.is_file() and p not in seen:
            extra.append(p)
            seen.add(p)
            break

classpath = os.pathsep.join(dict.fromkeys(p.as_posix() for p in required + extra))
print(f"classpath: {len(required)} required + {len(extra)} manifest libraries")

build = project / "build"
classes = build / "classes"
if classes.exists():
    shutil.rmtree(classes)
classes.mkdir(parents=True)

sources = sorted((bridge / "common/src/main/java").rglob("*.java"))
sources += sorted((bridge / "neoforge/src/main/java").rglob("*.java"))

javac = os.environ.get("QUESTGEN_JAVAC")
if not javac:
    cand = Path.home() / ".local/share/PrismLauncher/java/java-runtime-delta/bin/javac"
    javac = str(cand) if cand.is_file() else "javac"
args = [
    "--release",
    "21",
    "-proc:none",
    "-classpath",
    classpath,
    "-d",
    classes.as_posix(),
]
args += [s.as_posix() for s in sources]
argfile = build / "javac.args"
argfile.write_text("\n".join(json.dumps(a) for a in args), encoding="utf-8")
subprocess.run([javac, "@" + argfile.as_posix()], check=True)

jar = build / f"ftbquests-bridge-neoforge-1.21.1-{version}.jar"
with zipfile.ZipFile(jar, "w", zipfile.ZIP_DEFLATED) as archive:
    archive.writestr(
        "META-INF/MANIFEST.MF",
        f"Manifest-Version: 1.0\nImplementation-Version: {version}\n\n",
    )
    archive.write(project / "LICENSE", "LICENSE")
    for path in sorted(classes.rglob("*")):
        if path.is_file():
            archive.write(path, path.relative_to(classes).as_posix())
    for source_root in [
        bridge / "common/src/main/resources",
        bridge / "neoforge/src/main/resources",
    ]:
        if not source_root.exists():
            continue
        for path in sorted(source_root.rglob("*")):
            if not path.is_file():
                continue
            member = path.relative_to(source_root).as_posix()
            if member == "META-INF/neoforge.mods.toml":
                content = path.read_text(encoding="utf-8").replace(
                    "${version}", version
                )
                content = content.replace(
                    "${ftbQuestsMinVersion}", properties["ftb_quests_min_version"]
                )
                archive.writestr(member, content)
            else:
                archive.write(path, member)
print("wrote", jar)
