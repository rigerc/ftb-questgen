package main

// M9 acceptance (PLAN.md §7, §12): the full pipeline — scan → generate →
// spec check → build → lint → layout → balance, plus merge into a copy of
// a committed target book — passes end-to-end on THREE distinct synthetic
// content mods with real recipe graphs, in BOTH styles:
//
//	gemworks   a plain crafting/smelting chain (ore → gem → blade → sword)
//	weaveworks tag recipes (tag ingredients; a tag with two alternatives)
//	clockworks gated on another mod (neoforge:mod_loaded conditions and
//	           cross-mod prerequisite quests pulled from gearworks)
//
// Per mod and per style the test proves:
//
//   - generation is deterministic (two runs byte-identical specs);
//   - spec check accepts the draft with prose warnings only;
//   - build is deterministic (two runs byte-identical books) in the
//     requested style (--format 1.21 lang / 1.20 inline);
//   - the built book passes lint with zero BLOCKING findings (draft R9
//     TODO tokens are warnings, §6.8), layout with zero HARD findings,
//     and balance exits 0 with no flags under the default policy
//     (§8: the generator's own curve must not flag itself);
//   - merging the donor into a committed target book (lang-style donor →
//     host-crlf-tables, inline-style donor → the inline book) succeeds
//     and the merged result passes lint (zero blocking), layout (zero
//     hard) and balance (exit 0).
//
// The jars are built at test time with archive/zip (the repo's fixture
// convention — test helpers do not ship across packages); the mod
// definitions here are the committed fixture. Everything runs through the
// CLI layer's subcommand functions directly (no subprocesses, AGENTS.md
// #3) — the CLI is thin and delegates to the package APIs.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ftb-questgen/internal/spec"
)

// m9JarEntries is the three-mod fixture pack, one entry map per jar.
func m9FixturePack(t *testing.T) string {
	t.Helper()
	return writeCLIPack(t, t.TempDir(), map[string]map[string]string{
		"gemworks-1.0.0.jar": {
			"assets/gemworks/lang/en_us.json": `{"item.gemworks.raw_iris": "Raw Iris",` +
				` "item.gemworks.iris_gem": "Iris Gem", "item.gemworks.iris_blade": "Iris Blade",` +
				` "item.gemworks.iris_sword": "Iris Sword"}`,
			"data/gemworks/recipes/iris_gem.json": `{"type":"minecraft:smelting",` +
				`"ingredient":{"item":"gemworks:raw_iris"},"result":{"id":"gemworks:iris_gem","count":1}}`,
			"data/gemworks/recipes/iris_blade.json": `{"type":"minecraft:crafting_shaped","pattern":["GG"],` +
				`"key":{"G":{"item":"gemworks:iris_gem"}},"result":{"id":"gemworks:iris_blade","count":1}}`,
			"data/gemworks/recipes/iris_sword.json": `{"type":"minecraft:crafting_shaped","pattern":["B","S"],` +
				`"key":{"B":{"item":"gemworks:iris_blade"},"S":{"item":"minecraft:stick"}},` +
				`"result":{"id":"gemworks:iris_sword","count":1}}`,
		},
		"weaveworks-1.0.0.jar": {
			"assets/weaveworks/lang/en_us.json": `{"item.weaveworks.silk_thread": "Silk Thread",` +
				` "item.weaveworks.woven_cloth": "Woven Cloth", "item.weaveworks.loom": "Weaver's Loom"}`,
			"data/weaveworks/tags/items/thread.json": `{"values":["minecraft:string","weaveworks:silk_thread"]}`,
			"data/weaveworks/recipes/woven_cloth.json": `{"type":"minecraft:crafting_shaped","pattern":["TT"],` +
				`"key":{"T":{"tag":"weaveworks:thread"}},"result":{"id":"weaveworks:woven_cloth","count":1}}`,
			"data/weaveworks/recipes/loom.json": `{"type":"minecraft:crafting_shaped","pattern":["CC","SS"],` +
				`"key":{"C":{"item":"weaveworks:woven_cloth"},"S":{"item":"minecraft:stick"}},` +
				`"result":{"id":"weaveworks:loom","count":1}}`,
		},
		"gearworks-1.0.0.jar": {
			"assets/gearworks/lang/en_us.json": `{"item.gearworks.gear": "Cogwheel Gear"}`,
			"data/gearworks/recipes/gear.json": `{"type":"minecraft:crafting_shaped","pattern":["I I","III"],` +
				`"key":{"I":{"item":"minecraft:iron_ingot"}},"result":{"id":"gearworks:gear","count":1}}`,
		},
		"clockworks-1.0.0.jar": {
			"assets/clockworks/lang/en_us.json": `{"item.clockworks.brass_cog": "Brass Cog",` +
				` "item.clockworks.clockwork_core": "Clockwork Core", "item.clockworks.chronometer": "Chronometer"}`,
			// The gated recipes: they exist only when gearworks is loaded —
			// pack.requiredMods records that, gen pulls the gearworks quests
			// in as cross-mod prerequisites (§8 rule 5).
			"data/clockworks/recipes/brass_cog.json": `{"type":"minecraft:crafting_shaped",` +
				`"neoforge:conditions":[{"type":"neoforge:mod_loaded","modid":"gearworks"}],` +
				`"pattern":["GI"],"key":{"G":{"item":"gearworks:gear"},"I":{"item":"minecraft:iron_ingot"}},` +
				`"result":{"id":"clockworks:brass_cog","count":2}}`,
			"data/clockworks/recipes/clockwork_core.json": `{"type":"minecraft:crafting_shaped",` +
				`"neoforge:conditions":[{"type":"neoforge:mod_loaded","modid":"gearworks"}],` +
				`"pattern":["CG"],"key":{"C":{"item":"clockworks:brass_cog"},"G":{"item":"gearworks:gear"}},` +
				`"result":{"id":"clockworks:clockwork_core","count":1}}`,
			"data/clockworks/recipes/chronometer.json": `{"type":"minecraft:crafting_shaped","pattern":["C"],` +
				`"key":{"C":{"item":"clockworks:clockwork_core"}},` +
				`"result":{"id":"clockworks:chronometer","count":1}}`,
		},
	})
}

// m9Modules is one qid module per generated chapter line (§8 Ids: the
// reserved block 0x70–0x7F, one module per generated chapter), so three
// donors can coexist in one target book without id collisions.
var m9Modules = map[string]int{
	"gemworks":   0x70,
	"weaveworks": 0x71,
	"clockworks": 0x72,
}

// runM9Pipeline drives the whole chain for one mod in one style and
// returns the donor book directory. Every failure names the stage.
func runM9Pipeline(t *testing.T, mods, mod, format string) string {
	t.Helper()
	work := t.TempDir()
	specDir := filepath.Join(work, "spec")

	// --- generate (twice — byte-identical reruns) -------------------------
	module := m9Modules[mod]
	genArgs := func(out string) []string {
		return []string{
			"--pack", mods, "--mod", mod, "--out", out,
			"--module", "0x" + strings.ToUpper(strings.TrimPrefix(fmtHex2(module), "0x")),
		}
	}
	out1 := captureStdout(t, func() { generateCmd(genArgs(specDir)) })
	if !strings.Contains(out1, "this is a draft") {
		t.Fatalf("generate (%s/%s): stdout = %q, want the draft note", mod, format, out1)
	}
	specPath := filepath.Join(specDir, mod+".json")
	spec1, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("generate (%s/%s) wrote no spec: %v (stdout: %s)", mod, format, err, out1)
	}
	spec2dir := filepath.Join(work, "spec-again")
	captureStdout(t, func() { generateCmd(genArgs(spec2dir)) })
	spec2, err := os.ReadFile(filepath.Join(spec2dir, mod+".json"))
	if err != nil {
		t.Fatalf("generate rerun (%s/%s) wrote no spec: %v", mod, format, err)
	}
	if !bytes.Equal(spec1, spec2) {
		t.Errorf("generate (%s/%s) is not deterministic: two runs differ", mod, format)
	}

	// --- spec check: valid, prose warnings only ---------------------------
	_, checkOut := callCmd(t, specCheckCmd, append([]string{specPath}, "--mods", mods))
	if !strings.Contains(checkOut, "spec is valid") {
		t.Errorf("spec check (%s/%s) = %q, want valid", mod, format, checkOut)
	}
	if strings.Contains(checkOut, "not in jars:") {
		t.Errorf("spec check (%s/%s) flagged unknown items in a generated spec: %q", mod, format, checkOut)
	}

	// --- build (twice — byte-identical books, per style) -------------------
	book1 := filepath.Join(work, "book-1")
	_, buildOut := callCmd(t, buildCmd, []string{"--spec", specPath, "--out", book1, "--format", format})
	if strings.Contains(buildOut, "hard finding") || strings.Contains(buildOut, "not valid") {
		t.Errorf("build (%s/%s) reported a failure: %q", mod, format, buildOut)
	}
	if fi, err := os.Stat(filepath.Join(book1, "chapters")); err != nil || !fi.IsDir() {
		t.Fatalf("build (%s/%s) produced no chapters/ dir: %v (stdout: %s)", mod, format, err, buildOut)
	}
	book2 := filepath.Join(work, "book-2")
	callCmd(t, buildCmd, []string{"--spec", specPath, "--out", book2, "--format", format})
	assertDirsByteIdentical(t, book1, book2, "build rerun "+mod+"/"+format)

	// --- gates on the built book ------------------------------------------
	code, lintOut := callCmd(t, lintCmd, []string{book1})
	if code != 0 {
		t.Errorf("lint (%s/%s) exit = %d:\n%s", mod, format, code, lintOut)
	}
	code, layoutOut := callCmd(t, layoutCmd, []string{book1})
	if code != 0 {
		t.Errorf("layout (%s/%s) exit = %d:\n%s", mod, format, code, layoutOut)
	}
	code, balOut := callCmd(t, balanceCmd, []string{book1})
	if code != 0 {
		t.Errorf("balance (%s/%s) exit = %d:\n%s", mod, format, code, balOut)
	}
	if strings.Contains(balOut, "\nFLAG ") || strings.HasPrefix(balOut, "FLAG ") {
		t.Errorf("balance (%s/%s) flagged the generator's own curve:\n%s", mod, format, balOut)
	}
	return book1
}

// assertDirsByteIdentical walks two directory trees and fails unless the
// file sets and every file's bytes match exactly.
func assertDirsByteIdentical(t *testing.T, a, b, msg string) {
	var walk func(root string) map[string][]byte
	walk = func(root string) map[string][]byte {
		files := map[string][]byte{}
		entries, err := os.ReadDir(root)
		if err != nil {
			t.Fatalf("%s: %v", msg, err)
		}
		for _, e := range entries {
			p := filepath.Join(root, e.Name())
			if e.IsDir() {
				for name, data := range walk(p) {
					files[filepath.Join(e.Name(), name)] = data
				}
				continue
			}
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("%s: %v", msg, err)
			}
			files[e.Name()] = data
		}
		return files
	}
	fa, fb := walk(a), walk(b)
	if len(fa) != len(fb) {
		t.Errorf("%s: file count differs: %d vs %d", msg, len(fa), len(fb))
		return
	}
	for name, da := range fa {
		db, ok := fb[name]
		if !ok {
			t.Errorf("%s: %s exists only in the first run", msg, name)
			continue
		}
		if !bytes.Equal(da, db) {
			t.Errorf("%s: %s differs between runs", msg, name)
		}
	}
}

// fmtHex2 formats a module number as two uppercase hex digits.
func fmtHex2(n int) string {
	const digits = "0123456789ABCDEF"
	return string([]byte{digits[(n>>4)&0xF], digits[n&0xF]})
}

// TestM9PipelineBothStyles: the acceptance — three mods, both styles,
// every stage green.
func TestM9PipelineBothStyles(t *testing.T) {
	mods := m9FixturePack(t)
	for _, mod := range []string{"gemworks", "weaveworks", "clockworks"} {
		for _, format := range []string{"1.21", "1.20"} {
			t.Run(mod+"/"+format, func(t *testing.T) {
				runM9Pipeline(t, mods, mod, format)
			})
		}
	}
}

// TestM9GeneratedSpecsShowTheGraph: the crafted recipes must actually
// reach the spec — the chain, the tag alternatives and the cross-mod
// gating are visible in the generated quest graph (fixture sanity: the
// pipeline above would pass vacuously if the mods generated nothing).
func TestM9GeneratedSpecsShowTheGraph(t *testing.T) {
	mods := m9FixturePack(t)
	work := t.TempDir()

	generate := func(mod string) *spec.Spec {
		t.Helper()
		out := filepath.Join(work, "spec-"+mod)
		captureStdout(t, func() {
			generateCmd([]string{"--pack", mods, "--mod", mod, "--out", out,
				"--module", "0x" + fmtHex2(m9Modules[mod])})
		})
		data, err := os.ReadFile(filepath.Join(out, mod+".json"))
		if err != nil {
			t.Fatalf("generate %s: %v", mod, err)
		}
		sp, err := spec.Decode(data)
		if err != nil {
			t.Fatalf("generated %s spec does not decode: %v", mod, err)
		}
		return sp
	}
	depsOf := func(sp *spec.Spec) map[string][]string {
		m := map[string][]string{}
		for _, c := range sp.Chapters {
			for _, q := range c.Quests {
				m[q.ID] = q.Dependencies
			}
		}
		return m
	}

	// gemworks: the smelting/crafting chain — the sword's quest depends on
	// the blade's, which depends on the gem's.
	depsGw := depsOf(generate("gemworks"))
	if !containsAll(depsGw["gemworks.iris_sword"], "gemworks.iris_blade") {
		t.Errorf("gemworks chain broken: deps(gemworks.iris_sword) = %v", depsGw["gemworks.iris_sword"])
	}
	if !containsAll(depsGw["gemworks.iris_blade"], "gemworks.iris_gem") {
		t.Errorf("gemworks chain broken: deps(gemworks.iris_blade) = %v", depsGw["gemworks.iris_blade"])
	}
	if !containsAll(depsGw["gemworks.iris_gem"], "gemworks.raw_iris") {
		t.Errorf("gemworks chain broken: deps(gemworks.iris_gem) = %v", depsGw["gemworks.iris_gem"])
	}

	// weaveworks: the tag's two alternatives — the silk thread (no recipe
	// in the scan) is a prerequisite quest the cloth's quest depends on.
	depsWv := depsOf(generate("weaveworks"))
	if !containsAll(depsWv["weaveworks.woven_cloth"], "weaveworks.silk_thread") {
		t.Errorf("weaveworks tag prerequisite missing: deps = %v", depsWv["weaveworks.woven_cloth"])
	}

	// clockworks: gated on gearworks — the cross-mod prerequisite quests
	// are in the chapter, and the first clockworks quest depends on one.
	spCw := generate("clockworks")
	depsCw := depsOf(spCw)
	if _, ok := depsCw["gearworks.gear"]; !ok {
		var ids []string
		for _, c := range spCw.Chapters {
			for _, q := range c.Quests {
				ids = append(ids, q.ID)
			}
		}
		t.Errorf("clockworks gating: cross-mod prerequisite quest gearworks.gear missing (quests: %v)", ids)
	}
	found := false
	for id, deps := range depsCw {
		if strings.HasPrefix(id, "clockworks.") && containsAll(deps, "gearworks.gear") {
			found = true
		}
	}
	if !found {
		t.Errorf("clockworks gating: no clockworks quest depends on gearworks.gear (deps: %v)", depsCw)
	}
}

// TestM9MergeIntoTargetBooks: each donor merges into a copy of a
// committed target book in the matching style, and the merged result
// passes lint (zero blocking), layout (zero hard) and balance (exit 0).
func TestM9MergeIntoTargetBooks(t *testing.T) {
	mods := m9FixturePack(t)
	for _, tc := range []struct {
		mod, format, target string
	}{
		{"gemworks", "1.21", mergeFixture("host-crlf-tables")},
		{"weaveworks", "1.21", mergeFixture("host-crlf-tables")},
		{"clockworks", "1.21", mergeFixture("host-crlf-tables")},
		{"gemworks", "1.20", inlineTargetBook()},
		{"weaveworks", "1.20", inlineTargetBook()},
		{"clockworks", "1.20", inlineTargetBook()},
	} {
		t.Run(tc.mod+"/"+tc.format, func(t *testing.T) {
			donor := runM9Pipeline(t, mods, tc.mod, tc.format)
			out := filepath.Join(t.TempDir(), "merged")
			code, msg := callMergeCmd(t, []string{tc.target, donor, "--out", out})
			if code != 0 {
				t.Fatalf("merge (%s/%s) exit = %d (%s)", tc.mod, tc.format, code, msg)
			}
			code, lintOut := callCmd(t, lintCmd, []string{out})
			if code != 0 {
				t.Errorf("merged lint (%s/%s) exit = %d:\n%s", tc.mod, tc.format, code, lintOut)
			}
			code, layoutOut := callCmd(t, layoutCmd, []string{out})
			if code != 0 {
				t.Errorf("merged layout (%s/%s) exit = %d:\n%s", tc.mod, tc.format, code, layoutOut)
			}
			code, _ = callCmd(t, balanceCmd, []string{out})
			if code != 0 {
				t.Errorf("merged balance (%s/%s) exit = %d", tc.mod, tc.format, code)
			}
		})
	}
}

// inlineTargetBook is the committed inline-style target book.
func inlineTargetBook() string {
	return filepath.Join("..", "..", "testdata", "books", "inline")
}

// containsAll reports whether every needle appears in hay.
func containsAll(hay []string, needles ...string) bool {
	for _, n := range needles {
		found := false
		for _, s := range hay {
			if s == n {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
