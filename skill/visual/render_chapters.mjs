#!/usr/bin/env node
/** Render chapters of a running client's book — the OPTIONAL visual half of QA.
 *  Structural checks belong to scripts/layout_check.py (offline); this rig only
 *  answers "does it look good". Lives in visual/ and needs the bridge jar
 *  (visual/bootstrap-visual.sh) plus a running client with a loaded world.
 *
 *  usage: node visual/render_chapters.mjs <instance_minecraft_dir> [out_dir]
 *             [--only NAME ...]   full-size renders of these chapters only
 *             [--sheet-only]      skip full-size renders entirely
 *         (or env QUESTGEN_MC_DIR / QUESTGEN_OUT)
 *
 *  Default mode: a contact sheet (every chapter at fit zoom, downscaled for
 *  review via contact_sheet.html) plus full-size PNGs ONLY for chapters named
 *  in --only (layout_check or verify_load findings). Writes report.json with
 *  contentBounds / viewport / outOfViewport[] and echoes the requested
 *  chapter id + title so a stale book cannot be mistaken for the render.
 *  Waits on GET /client/state (ready && !captureBusy) before each capture —
 *  never sleeps. Do not run renders while a merge is writing the book.
 */
import { readFileSync, writeFileSync, mkdirSync, readdirSync, existsSync } from "node:fs";

const argv = process.argv.slice(2);
const only = [];
const flags = [];
for (let i = 0; i < argv.length; i++) {
  if (argv[i] === "--only") {
    while (argv[i + 1] && !argv[i + 1].startsWith("--")) only.push(argv[++i]);
  } else flags.push(argv[i]);
}
const sheetOnly = flags.includes("--sheet-only");
let instance = process.env.QUESTGEN_MC_DIR;
let outDir = process.env.QUESTGEN_OUT || `${instance ?? ""}/../../questgen-renders`;
const positional = [];
for (const f of flags) if (!f.startsWith("--")) positional.push(f);
if (positional.length >= 1) instance = positional[0];
if (positional.length >= 2) outDir = positional[1];
if (!instance) {
  console.error("usage: node visual/render_chapters.mjs <instance_minecraft_dir> [out_dir] [--only NAME ...]");
  process.exit(2);
}
const runtime = JSON.parse(readFileSync(`${instance}/config/ftbquests-bridge/runtime.json`, "utf8"));
const base = `http://127.0.0.1:${runtime.port}`;
const auth = { "Authorization": `Bearer ${runtime.token}`, "Content-Type": "application/json" };
mkdirSync(outDir, { recursive: true });

async function state() {
  const r = await fetch(`${base}/client/state`, { headers: auth });
  return r.json();
}

/** Poll /client/state until the client can capture; never sleep blindly. */
async function waitReady(timeoutMs = 60000) {
  const deadline = Date.now() + timeoutMs;
  let last = null;
  while (Date.now() < deadline) {
    last = await state();
    if (last.ready && !last.captureBusy && last.worldLoaded) return last;
    await new Promise(res => setTimeout(res, 250)); // poll tick, not a fixed wait
  }
  throw new Error(`client not ready after ${timeoutMs}ms: ${JSON.stringify({
    ready: last?.ready, captureBusy: last?.captureBusy, worldLoaded: last?.worldLoaded })}`);
}

async function render(body) {
  await waitReady();
  const r = await fetch(`${base}/client/render`, { method: "POST", headers: auth, body: JSON.stringify(body) });
  const j = await r.json();
  if (j.error) throw new Error(JSON.stringify(j.error));
  return j;
}

// chapter id + title from the book on disk (the report must echo what was
// requested so a stale book in memory is detectable)
const chaptersDir = `${instance}/config/ftbquests/quests/chapters`;
const langPath = `${instance}/config/ftbquests/quests/lang/en_us.snbt`;
const lang = existsSync(langPath) ? readFileSync(langPath, "utf8") : "";
const files = readdirSync(chaptersDir).filter(f => f.endsWith(".snbt")).sort();
const targets = [];
for (const f of files) {
  const text = readFileSync(`${chaptersDir}/${f}`, "utf8");
  const id = text.match(/^\tid: "([0-9A-F]{16})"/m)?.[1];
  if (!id) continue;
  const name = text.match(/^filename: "([^"]+)"/m)?.[1] ?? f.replace(".snbt", "");
  const title = (lang.match(new RegExp(`chapter\\.${id}\\.title:\\s*"([^"]*)"`))?.[1] ?? "")
    .replace(/&[0-9a-z]/g, "").trim();
  // node coordinates for the outOfViewport[] check
  const nodes = [...text.matchAll(/^\t\t\tid: "([0-9A-F]{16})"[\s\S]*?\t\t\tx: (-?[\d.]+)d[\s\S]*?\t\t\ty: (-?[\d.]+)d/gm)]
    .map(m => ({ id: m[1], x: parseFloat(m[2]), y: parseFloat(m[3]) }));
  targets.push({ file: f, name, id, title, nodes });
}

const wanted = only.length ? targets.filter(t => only.includes(t.name) || only.includes(t.file.replace(".snbt", ""))) : [];
const sheet = sheetOnly ? [] : targets;
console.log(`contact sheet: ${sheet.length} chapter(s); full-size: ${wanted.map(t => t.name).join(", ") || "none"}`);

const report = [];
async function capture(t, kind) {
  const requested = { id: t.id, title: t.title, filename: t.name, file: t.file };
  try {
    const res = await render({ kind: "chapter", id: t.id, fit: kind === "sheet", guiScale: 2 });
    const png = Buffer.from(res.image.data, "base64");
    const file = `${outDir}/${kind === "sheet" ? "contact" : "full"}/${t.name}.png`;
    mkdirSync(file.replace(/\/[^/]+$/, ""), { recursive: true });
    writeFileSync(file, png);
    const view = res.view ?? {};
    const viewport = res.viewport ?? view.viewport ?? null;
    const contentBounds = res.contentBounds ?? view.contentBounds ?? null;
    // outOfViewport[]: disk node coords outside the viewport the game reported
    let outOfViewport = [];
    if (viewport && typeof viewport.minX === "number") {
      outOfViewport = t.nodes.filter(n =>
        n.x < viewport.minX || n.x > viewport.maxX || n.y < viewport.minY || n.y > viewport.maxY
      ).map(n => n.id);
    }
    const row = {
      kind, file, name: t.name, bytes: png.length,
      requested, view, contentBounds, viewport, outOfViewport,
      zoom: view.zoom ?? null,
    };
    report.push(row);
    console.log(`OK [${kind}] ${t.name}: ${png.length} bytes (zoom ${row.zoom})` +
      (row.outOfViewport.length ? ` — ${row.outOfViewport.length} node(s) out of viewport` : ""));
  } catch (e) {
    report.push({ kind, requested, error: String(e) });
    console.log(`FAIL [${kind}] ${t.name}: ${e.message || e}`);
  }
}

for (const t of sheet) await capture(t, "sheet");
for (const t of wanted) await capture(t, "full");

// HTML contact sheet: the full PNGs downscaled in the browser (zero deps)
if (sheet.length) {
  const html = `<!doctype html><meta charset="utf-8"><title>questgen contact sheet</title>
<style>body{background:#111;color:#eee;font-family:sans-serif}figure{display:inline-block;margin:8px;vertical-align:top}
img{width:320px;image-rendering:pixelated}figcaption{font-size:12px;max-width:320px}</style>
<h1>questgen contact sheet — ${sheet.length} chapters</h1>
${sheet.map(t => `<figure><img src="contact/${t.name}.png"><figcaption>${t.title || t.name}<br>${t.id}</figcaption></figure>`).join("\n")}
`;
  writeFileSync(`${outDir}/contact_sheet.html`, html);
}

writeFileSync(`${outDir}/report.json`, JSON.stringify({
  requestedBook: `${instance}/config/ftbquests/quests`,
  chapters: report,
}, null, 2));
const bad = report.filter(r => r.error).length;
console.log(`done: ${report.length - bad} captured, ${bad} failed`);
