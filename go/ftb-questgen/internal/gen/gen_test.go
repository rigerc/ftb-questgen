package gen

// Generator tests (PLAN.md §7 M7 row, §8, §10): the fixture jar's
// graph → draft spec, golden-pinned; determinism; the cycle hard error;
// the reciprocal storage-pair pruning; density and max-depth caps; and
// the end-to-end contract — the generated spec validates, and build
// turns it into a book with zero hard findings.

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"ftb-questgen/internal/emit"
	"ftb-questgen/internal/gates"
	"ftb-questgen/internal/pack"
	"ftb-questgen/internal/spec"
	"ftb-questgen/internal/style"
)

var update = flag.Bool("update", false, "regenerate the gen goldens")

func generateFixture(t *testing.T, mod string, opts ...func(*Options)) (*spec.Spec, []string, Stats) {
	t.Helper()
	content, err := pack.ScanContent(fixturePack(t))
	if err != nil {
		t.Fatalf("ScanContent: %v", err)
	}
	o := Options{Mod: mod}
	for _, f := range opts {
		f(&o)
	}
	res, err := Generate(content, o)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	return res.Spec, res.Warnings, res.Stats
}

// TestGenerateFixtureGraph pins the §8 semantics on the fixture pack:
// chains from the graph, uncraftable prerequisites as their own quests,
// ubiquitous dedup, cross-mod-less tasks, the smelting observation
// reading, result counts, and the golden spec's exact bytes.
func TestGenerateFixtureGraph(t *testing.T) {
	sp, _, stats := generateFixture(t, "testcore")

	if len(sp.Chapters) != 1 {
		t.Fatalf("chapters = %d, want 1", len(sp.Chapters))
	}
	c := sp.Chapters[0]
	if c.Filename != "testcore" {
		t.Errorf("filename = %q", c.Filename)
	}
	if c.Title != "Testcore" || c.GroupTitle != "TESTCORE" {
		t.Errorf("chapter title/group = %q/%q", c.Title, c.GroupTitle)
	}
	if !sp.ModuleSet || sp.Module != 0x70 {
		t.Errorf("module = %d (set=%v), want 0x70", sp.Module, sp.ModuleSet)
	}
	if sp.Schema != spec.SchemaName {
		t.Errorf("schema marker = %q", sp.Schema)
	}

	// The spine: every craftable testcore item is a quest; the
	// prerequisites (raw chunk, iron ingot) and the ubiquitous
	// intermediates (redstone, glass) join them. The lang-only,
	// unreferenced decorative gear of the real fixture pack is absent
	// here by construction.
	byID := map[string]*spec.Quest{}
	for _, q := range c.Quests {
		byID[q.ID] = q
	}
	if testing.Verbose() {
		for i, q := range c.Quests {
			t.Logf("quest[%d] %s deps=%v rewards=%d", i, q.ID, q.Dependencies, len(q.Rewards))
		}
	}
	for _, want := range []string{
		"testcore.iron_dust", "testcore.wrought_iron_ingot", "testcore.iron_plate",
		"testcore.screw", "testcore.plate_press", "testcore.machine_frame",
		"testcore.raw_iron_chunk", "minecraft.iron_ingot",
		"minecraft.redstone", "minecraft.glass",
	} {
		if _, ok := byID[want]; !ok {
			t.Errorf("quest %q missing (quests = %d)", want, len(c.Quests))
		}
	}

	// Chain from the graph: plate ← wrought ← raw chunk; plate's tag has
	// two alternatives, the vanilla ingot is the uncraftable one.
	if deps := byID["testcore.iron_plate"].Dependencies; !equalStrings(deps,
		[]string{"minecraft.iron_ingot", "testcore.wrought_iron_ingot"}) {
		t.Errorf("iron_plate deps = %v", deps)
	}
	if deps := byID["testcore.wrought_iron_ingot"].Dependencies; !equalStrings(deps,
		[]string{"testcore.raw_iron_chunk"}) {
		t.Errorf("wrought deps = %v", deps)
	}

	// Ubiquitous dedup: redstone and glass are ONE quest each; both
	// machines depend on the shared redstone quest; the press also on
	// glass. The shared quests themselves point at nothing (§8 rule 4).
	if deps := byID["minecraft.redstone"].Dependencies; len(deps) != 0 {
		t.Errorf("shared redstone quest has deps %v", deps)
	}
	if deps := byID["minecraft.glass"].Dependencies; len(deps) != 0 {
		t.Errorf("shared glass quest has deps %v", deps)
	}
	if deps := byID["testcore.plate_press"].Dependencies; !equalStrings(deps,
		[]string{"minecraft.glass", "minecraft.redstone", "testcore.iron_plate"}) {
		t.Errorf("plate_press deps = %v", deps)
	}
	if deps := byID["testcore.machine_frame"].Dependencies; !equalStrings(deps,
		[]string{"minecraft.redstone", "testcore.iron_plate"}) {
		t.Errorf("machine_frame deps = %v", deps)
	}

	// Task type follows the recipe.
	wrought := byID["testcore.wrought_iron_ingot"]
	if wrought.Tasks[0].Type != "item" || !wrought.Tasks[0].Has("consume_items") {
		t.Errorf("wrought task = %+v, want an item task with consume_items (smelting)", wrought.Tasks[0])
	}
	dust := byID["testcore.iron_dust"]
	if got := dust.Tasks[0].IntValue("count"); got != 2 {
		t.Errorf("iron_dust task count = %d, want the recipe's result count 2", got)
	}
	if dust.Tasks[0].Has("consume_items") {
		t.Error("crafting task must consume items")
	}
	screw := byID["testcore.screw"]
	if got := screw.Tasks[0].IntValue("count"); got != 3 {
		t.Errorf("screw task count = %d, want 3", got)
	}

	// Prerequisites read as "Acquire".
	if s := byID["minecraft.iron_ingot"].Subtitle; !strings.HasPrefix(s, "Acquire:") {
		t.Errorf("iron_ingot subtitle = %q", s)
	}
	// Titles templated from display names.
	if s := byID["testcore.iron_plate"].Subtitle; s != "Craft or collect: Iron Plate" {
		t.Errorf("iron_plate subtitle = %q", s)
	}
	if t2 := byID["testcore.wrought_iron_ingot"].Subtitle; t2 != "Smelt or cook: Wrought Iron Ingot" {
		t.Errorf("wrought subtitle = %q", t2)
	}

	// Prose: description lines are TODO tokens keyed on the quest.
	for _, q := range c.Quests {
		if len(q.Description) != 1 || !strings.HasPrefix(q.Description[0], "TODO:testcore."+q.ID+".") {
			t.Errorf("quest %s description = %v, want one TODO token", q.ID, q.Description)
		}
	}

	// Rewards: the finale tier (depth 2: machine_frame, plate_press,
	// screw) rewards its own item; the iron-dust quest caught the
	// sprinkle (every fourth quest, pool rotation); the rest carry the
	// XP fallback (base 50 + 25×0).
	if r := byID["testcore.screw"].Rewards; len(r) != 1 || r[0].Type != "item" || r[0].StringValue("item") != "testcore:screw" {
		t.Errorf("screw rewards = %+v", r)
	}
	if r := byID["testcore.iron_dust"].Rewards; len(r) != 1 || r[0].Type != "xp" || r[0].IntValue("xp") != 50 {
		var parts []string
		for _, rr := range byID["testcore.iron_dust"].Rewards {
			parts = append(parts, rr.Type+" "+rr.StringValue("item")+" x"+fmtInt(rr.IntValue("count")))
		}
		t.Errorf("iron_dust rewards = %v, want the xp fallback", parts)
	}
	// The sprinkle: with this fixture's document order, the fourth
	// quest (index 3) is the shared redstone quest — a prerequisite, so
	// no sprinkle fires and it keeps the xp fallback. The sprinkle
	// itself is pinned by TestRewardSprinkle.
	if r := byID["minecraft.redstone"].Rewards; len(r) != 1 || r[0].Type != "xp" || r[0].IntValue("xp") != 50 {
		var parts []string
		for _, rr := range byID["minecraft.redstone"].Rewards {
			parts = append(parts, rr.Type+" "+rr.StringValue("item")+" x"+fmtInt(rr.IntValue("count")))
		}
		t.Errorf("redstone rewards = %v, want the xp fallback", parts)
	}
	for _, id := range []string{"minecraft.glass", "testcore.raw_iron_chunk", "testcore.iron_plate"} {
		r := byID[id].Rewards
		if len(r) != 1 || r[0].Type != "xp" || r[0].IntValue("xp") != 50 {
			t.Errorf("%s rewards = %+v, want one xp 50 (fallback curve)", id, r)
		}
	}

	// Stats: 6 mod quests (the raw chunk is a testcore item even though
	// uncraftable), 3 cross-namespace prerequisites, 10 quests.
	if stats.ModQuests != 6 || stats.Prereqs != 3 || stats.Quests != 10 {
		t.Errorf("stats = %+v, want 6 mod + 3 cross-namespace = 10 quests", stats)
	}

	// The draft validates (spec check will warn only on prose).
	if errs := spec.Validate(sp); len(errs) > 0 {
		t.Errorf("generated spec does not validate: %v", errs)
	}

	// Golden spec (byte-identical regeneration, §10).
	assertGolden(t, sp, "testcore.json")
}

// TestGenerateDeterministic: two runs on the same scan give
// byte-identical specs (§8: same pack + flags + module ⇒ byte-identical).
func TestGenerateDeterministic(t *testing.T) {
	content, err := pack.ScanContent(fixturePack(t))
	if err != nil {
		t.Fatal(err)
	}
	a, err := Generate(content, Options{Mod: "testcore"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := Generate(content, Options{Mod: "testcore"})
	if err != nil {
		t.Fatal(err)
	}
	ea, err := spec.Encode(a.Spec)
	if err != nil {
		t.Fatal(err)
	}
	eb, err := spec.Encode(b.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if string(ea) != string(eb) {
		t.Error("two generations differ — output is not deterministic")
	}
}

// TestGenerateCycleIsHardError: a crafted three-item cycle fails
// generation naming the cycle (§8 rule 5).
func TestGenerateCycleIsHardError(t *testing.T) {
	content, err := pack.ScanContent(cyclePack(t))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Generate(content, Options{Mod: "cycmod"})
	if err == nil {
		t.Fatal("cyclic graph must fail generation")
	}
	for _, want := range []string{"dependency cycle", "cycmod.a", "cycmod.b", "cycmod.c"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("cycle error %q does not name %q", err, want)
		}
	}
}

// TestGenerateReciprocalPruned: a storage pair (plate ↔ nuggets) is not
// a cycle error — the oracle's reciprocal-edge rule — and one direction
// survives deterministically (byte-order-first item loses its edge; the
// later item keeps depending on it).
func TestGenerateReciprocalPruned(t *testing.T) {
	content := &pack.Content{
		Items: []string{"pairmod:plate", "pairmod:nugget"},
		Names: map[string]string{"pairmod:plate": "Plate", "pairmod:nugget": "Nugget"},
		Recipes: []pack.Recipe{
			{Jar: "pairmod-1.jar", File: "data/pairmod/recipes/plate.json",
				Namespace: "pairmod", Type: "minecraft:crafting_shaped",
				Result: "pairmod:plate", Ingredients: []string{"pairmod:nugget"}},
			{Jar: "pairmod-1.jar", File: "data/pairmod/recipes/nugget.json",
				Namespace: "pairmod", Type: "minecraft:crafting_shapeless",
				Result: "pairmod:nugget", Ingredients: []string{"pairmod:plate"}},
		},
	}
	res, err := Generate(content, Options{Mod: "pairmod"})
	if err != nil {
		t.Fatalf("storage pair must not be a cycle error: %v", err)
	}
	byID := map[string]*spec.Quest{}
	for _, q := range res.Spec.Chapters[0].Quests {
		byID[q.ID] = q
	}
	// Byte order: "nugget" < "plate", so the nugget loses its edge and
	// the plate keeps depending on it — the deterministic surviving
	// direction of the oracle's live-read pruning.
	if deps := byID["pairmod.plate"].Dependencies; !equalStrings(deps, []string{"pairmod.nugget"}) {
		t.Errorf("plate deps = %v, want [pairmod.nugget] (the surviving direction)", deps)
	}
	if deps := byID["pairmod.nugget"].Dependencies; len(deps) != 0 {
		t.Errorf("nugget deps = %v, want none (byte-order-first item loses its edge)", deps)
	}
}

// TestStoragePairDepthPinnedByteOrder: the in-stack rule makes a
// storage pair's memoized depths depend on which member the recursion
// enters first — Go map order is random, the oracle's dict order is
// insertion (registry-byte) order. buildGraph therefore iterates the
// depth pass in byte order, and this test pins the outcome: the
// byte-order-first item ("nugget" < "plate") is computed first and ends
// up DEEPER (its depth is derived through the cycle), the later one
// shallower. Without the ordered pass two runs of a real pack pick
// different quest sets (found on the pack-b-oritech scan, M9 — a paint
// variant flipped between generate runs).
func TestStoragePairDepthPinnedByteOrder(t *testing.T) {
	content := &pack.Content{
		Items: []string{"pairmod:plate", "pairmod:nugget"},
		Names: map[string]string{"pairmod:plate": "Plate", "pairmod:nugget": "Nugget"},
		Recipes: []pack.Recipe{
			{Jar: "pairmod-1.jar", File: "data/pairmod/recipes/plate.json",
				Namespace: "pairmod", Type: "minecraft:crafting_shaped",
				Result: "pairmod:plate", Ingredients: []string{"pairmod:nugget"}},
			{Jar: "pairmod-1.jar", File: "data/pairmod/recipes/nugget.json",
				Namespace: "pairmod", Type: "minecraft:crafting_shapeless",
				Result: "pairmod:nugget", Ingredients: []string{"pairmod:plate"}},
		},
	}
	g := &generator{content: content, opts: Options{Mod: "pairmod"},
		warnings: map[string]bool{}, warnOrder: []string{}}
	g.buildGraph()
	if got := g.depth["pairmod:nugget"]; got != 2 {
		t.Errorf("depth(nugget) = %d, want 2 (byte-order-first: computed through the cycle)", got)
	}
	if got := g.depth["pairmod:plate"]; got != 1 {
		t.Errorf("depth(plate) = %d, want 1 (computed second, with the pair already rooted)", got)
	}
	if _, err := Generate(content, Options{Mod: "pairmod"}); err != nil {
		t.Errorf("the pinned depths must not break generation: %v", err)
	}
}

// TestGenerateUnknownMod: a mod with no recipes is an error (the
// oracle's behavior), never an empty chapter.
func TestGenerateUnknownMod(t *testing.T) {
	content, err := pack.ScanContent(fixturePack(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(content, Options{Mod: "nomod"}); err == nil {
		t.Error("unknown mod must error")
	}
	if _, err := Generate(content, Options{Mod: ""}); err == nil {
		t.Error("missing --mod must error")
	}
}

// TestGenerateDensityAndDepth pin the two caps:
//   - --density trims quests outside the selected mod spine (deepest,
//     least-central first) and drops their dependents' edges with them —
//     the cap is exact;
//   - --max-depth drops items deeper than the cap (their dependents go
//     with them).
func TestGenerateDensityAndDepth(t *testing.T) {
	sp, warnings, stats := generateFixture(t, "testcore", func(o *Options) { o.Density = 4 })
	if stats.Quests != 4 {
		t.Errorf("quests = %d, want the --density cap 4", stats.Quests)
	}
	// The trimmed prerequisites' edges must not dangle: every dependency
	// resolves within the chapter.
	ids := map[string]bool{}
	for _, q := range sp.Chapters[0].Quests {
		ids[q.ID] = true
	}
	for _, q := range sp.Chapters[0].Quests {
		for _, d := range q.Dependencies {
			if !ids[d] {
				t.Errorf("quest %s depends on trimmed quest %s", q.ID, d)
			}
		}
	}
	found := false
	for _, w := range warnings {
		if strings.Contains(w, "trimmed") {
			found = true
		}
	}
	if !found {
		t.Errorf("warnings %v must name the trim", warnings)
	}

	// Depth cap: tier ≤ 1 — the three mod items (iron_dust, wrought,
	// iron_plate) plus their prerequisites (raw chunk, iron ingot). The
	// tier-2 machines are gone, and with them the redstone/glass
	// prerequisites (nothing selected references them).
	sp, _, stats = generateFixture(t, "testcore", func(o *Options) { o.MaxDepth = 1 })
	if stats.Quests != 5 {
		t.Errorf("quests = %d, want 5 (tier ≤ 1)", stats.Quests)
	}
	for _, q := range sp.Chapters[0].Quests {
		if q.ID == "testcore.screw" || q.ID == "testcore.plate_press" || q.ID == "testcore.machine_frame" {
			t.Errorf("depth-2 quest %s survived --max-depth 1", q.ID)
		}
	}
}

// TestGenerateCrossModLinks: generating for testmach produces the
// cross-mod prerequisite quests (§8 rule 5) — the press depends on the
// testcore iron-plate quest, which carries its own chain into the
// chapter as prerequisites.
func TestGenerateCrossModLinks(t *testing.T) {
	sp, _, _ := generateFixture(t, "testmach")
	byID := map[string]*spec.Quest{}
	for _, q := range sp.Chapters[0].Quests {
		byID[q.ID] = q
	}
	press, ok := byID["testmach.press"]
	if !ok {
		t.Fatalf("press quest missing (quests: %v)", keys(byID))
	}
	if !equalStrings(press.Dependencies, []string{"minecraft.redstone", "testcore.iron_plate", "testcore.screw"}) {
		t.Errorf("press deps = %v, want cross-mod links to testcore quests", press.Dependencies)
	}
	if _, ok := byID["testcore.iron_plate"]; !ok {
		t.Error("cross-mod prerequisite quest testcore.iron_plate missing")
	}
	if errs := spec.Validate(sp); len(errs) > 0 {
		t.Errorf("cross-mod spec does not validate: %v", errs)
	}
}

// TestGenerateBuildsCleanBook: the end-to-end acceptance — the generated
// spec builds into a book with ZERO hard lint/layout findings (the
// emitter's gate fails the build on any hard finding, so success is the
// proof). Draft warnings — R9 TODO tokens and L9 line crossings — are
// expected and allowed.
func TestGenerateBuildsCleanBook(t *testing.T) {
	sp, _, _ := generateFixture(t, "testcore")
	res, err := emit.Build(sp, emit.Options{Module: sp.Module, Style: style.StyleLang, Dir: filepath.Join(t.TempDir(), "book")})
	if err != nil {
		t.Fatalf("build of the generated spec failed (a hard finding or worse): %v", err)
	}
	for _, f := range res.Findings {
		if f.Severity == gates.Hard {
			t.Errorf("unexpected hard finding: %v", f)
		}
	}
}

func keys(m map[string]*spec.Quest) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}

func fmtInt(n int64) string { return strconv.FormatInt(n, 10) }

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// assertGolden compares the encoded spec against
// testdata/golden/gen/<name> (byte-identical regeneration, §10).
func assertGolden(t *testing.T, sp *spec.Spec, name string) {
	t.Helper()
	data, err := spec.Encode(sp)
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("..", "..", "testdata", "golden", "gen", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden: %v (run with -update)", err)
	}
	if string(want) != string(data) {
		t.Errorf("generated spec differs from golden\n--- golden\n%s\n--- generated\n%s", want, data)
	}
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func readFile(path string) ([]byte, error) { return os.ReadFile(path) }
