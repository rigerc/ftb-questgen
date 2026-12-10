// Package gen synthesizes a draft quest spec from a pack's recipe graph
// (PLAN.md §8 — generation is core; the M7 milestone). The semantics are
// the ones the reference engines pin, clean-room re-derived:
//
//   - the recipe-graph oracle: FUQ tools/derive_chapter.py (vendored,
//     wrapped by the canonical skill's derive_donor.py) — result <-
//     ingredients with tags resolved, recipes as ALTERNATIVES (an item
//     needs one of its recipes, not the union), depth as a minimum over
//     alternatives, reciprocal (storage-pair) edges pruned, and the
//     recipe pick keeping the cheapest recipe's ingredients as parents;
//   - the manifest oracle: FUQ tools/extract_item_ids.py via the skill's
//     manifest.py — item existence is lang-key + recipe-id evidence;
//   - §8's own rules: uncraftable prerequisites become their own quests;
//     an item's quest depends on everything it cannot itself craft (the
//     chains come from the graph, not heuristics); ubiquitous
//     intermediates deduplicate into chapter-level prerequisite quests;
//     cross-mod links are first-class; a cycle is a HARD error naming it;
//   - §8 rewards: item rewards from the pack scan, the XP fallback curve
//     (base + perChapter × chapterIndex), reward tables NEVER generated.
//
// What it deliberately does NOT port from the oracle: variant-family
// collapsing (§8 has no collapsing rule; --density and --max-depth shape
// the output instead) and the --analyse report. Divergences are
// documented at the code that diverges.
//
// Determinism (AGENTS.md #5): same Content + same Options ⇒ a
// byte-identical spec. Every iteration walks sorted collections ("recipe
// iteration in registry-name byte order" — Content.Recipes is sorted by
// result item id); no map order reaches the output; ids are spec-local
// names, the qid numbers being build-time (internal/emit), so generate
// mints nothing.
package gen

import (
	"fmt"
	"regexp"
	"sort"

	"ftb-questgen/internal/pack"
	"ftb-questgen/internal/spec"
)

// Options are generate's knobs.
type Options struct {
	// Mod is the target mod id (required): the chapter is drafted for
	// this mod's own items; other packs' items appear as prerequisites.
	Mod string
	// Module is the qid module recorded in the spec (PLAN.md §8 Ids). 0
	// → spec.DefaultModule. Generated content claims the reserved block
	// 0x70–0x7F; anything outside is a hard error, matching the build
	// gate.
	Module int
	// Density caps the quests in the generated chapter; 0 = uncapped.
	// When the closure exceeds the cap, prerequisite quests are trimmed
	// first (deepest, least-central first) and their now-dangling
	// dependency edges are dropped with them.
	Density int
	// MaxDepth caps the prerequisite chain depth (graph depth from the
	// recipe roots); 0 = uncapped. Items deeper than the cap are not
	// turned into quests.
	MaxDepth int
	// Ubiquitous are the items deduplicated into chapter-level
	// prerequisite quests (§8 rule 4: glass, paper, redstone, sticks —
	// every quest that needs them depends on ONE shared quest, and the
	// shared quest's own chain is not expanded). nil → DefaultUbiquitous;
	// an empty non-nil slice disables the dedup.
	Ubiquitous []string
	// Rewards is the reward policy (XP curve + item-reward policy).
	Rewards RewardPolicy
}

// DefaultUbiquitous is §8 rule 4's list: the intermediates so common that
// per-item chains would repeat them everywhere.
var DefaultUbiquitous = []string{
	"minecraft:glass",
	"minecraft:paper",
	"minecraft:redstone",
	"minecraft:stick",
}

// Result is one generation run.
type Result struct {
	Spec *spec.Spec
	// Warnings are the draft's advisory problems (unknown ingredient
	// tokens dropped, gated recipes skipped, cap trims), sorted.
	Warnings []string
	// Stats summarize the run for the CLI.
	Stats Stats
}

// Stats are the generation counters.
type Stats struct {
	Items      int // craftable items of the target mod
	Recipes    int // usable recipes of the target mod
	Quests     int // quests in the generated chapter
	Prereqs    int // of those, prerequisite (non-mod) quests
	ModQuests  int
	CycleFound bool // always false on success (a cycle is a hard error)
}

// Generate runs the pipeline: recipe graph → quest selection → draft
// spec. The returned spec passes spec.Validate by construction — the
// caller (CLI) still validates defensively before writing.
func Generate(content *pack.Content, opts Options) (*Result, error) {
	if err := checkOptions(opts); err != nil {
		return nil, err
	}
	g := &generator{
		content:   content,
		opts:      opts,
		warnings:  map[string]bool{},
		warnOrder: []string{},
	}
	sp, err := g.run()
	if err != nil {
		return nil, err
	}
	res := &Result{
		Spec:     sp,
		Warnings: g.sortedWarnings(),
		Stats:    g.stats,
	}
	return res, nil
}

// modIDRe is the shape of a mod id (Minecraft loader convention:
// lowercase alphanumerics, underscores and dashes).
var modIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_\-]*$`)

func checkOptions(opts Options) error {
	if opts.Mod == "" {
		return fmt.Errorf("gen: --mod is required (the chapter's target mod id)")
	}
	if !modIDRe.MatchString(opts.Mod) {
		return fmt.Errorf("gen: --mod %q is not a mod id (lowercase letters, digits, _ and -)", opts.Mod)
	}
	module := opts.Module
	if module == 0 {
		module = spec.DefaultModule
	}
	if module < 0x70 || module > 0x7F {
		return fmt.Errorf("gen: module 0x%02X is outside the reserved block for generated content (0x70–0x7F)", module)
	}
	return nil
}

// generator carries one run's state.
type generator struct {
	content   *pack.Content
	opts      Options
	warnings  map[string]bool
	warnOrder []string
	stats     Stats

	// The graph (built by buildGraph, graph.go).
	items      map[string]bool          // every known item id
	craft      map[string][]pack.Recipe // result id → alternative recipes
	resolved   map[string][]string      // recipeKey → resolved ingredient items
	depth      map[string]int           // FUQ min-over-alternatives depth
	chosen     map[string]*pack.Recipe  // the cheapest recipe per craftable item
	graphDeps  map[string][]string      // chosen, pruned dependency edges (craftable parents)
	questDeps  map[string][]string      // graph deps + uncraftable prerequisites
	centrality map[string]int
	ubiquitous map[string]bool
}

func (g *generator) warnf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if !g.warnings[msg] {
		g.warnings[msg] = true
		g.warnOrder = append(g.warnOrder, msg)
	}
}

func (g *generator) sortedWarnings() []string {
	ws := append([]string(nil), g.warnOrder...)
	sort.Strings(ws)
	return ws
}
