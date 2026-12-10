package gen

// Selection, closure and chapter assembly — §8's shape rules:
//
//   - the target mod's own craftable items are the chapter's spine
//     (every craftable item is a node, §8 rule 1), depth-filtered by
//     --max-depth and density-capped by --density (the oracle's
//     tier-proportional pick: keep the shape of the tree, take
//     proportionally from each depth tier, the most central items
//     first);
//   - prerequisite closure: every dependency of a selected quest —
//     craftable (including OTHER MODS' items: cross-mod links are
//     first-class, §8 rule 5) or uncraftable (ores, gems, mob drops,
//     §8 rule 2) — becomes its own quest, recursively;
//   - ubiquitous intermediates (§8 rule 4) are deduplicated: every
//     quest that needs one depends on ONE shared chapter-level quest
//     whose own chain is not expanded;
//   - when the closure exceeds --density, prerequisite quests are
//     trimmed deepest-first and dangling dependency edges drop with
//     them (a cap, documented in the warnings);
//   - task type follows the recipe (§8 Tasks and rewards): crafting →
//     an item task of the result; smelting/cooking → the same item task
//     with consume_items: false (the "observation" reading — the player
//     submits, nothing is consumed); an item with no existence evidence
//     (lang keys + recipe ids) falls back to a checkmark task, the
//     oracle's documented fallback for non-item nodes;
//   - prose: titles/subtitles templated from item display names (lang
//     keys; prettified path as fallback, the emitter's own rule);
//     description lines are TODO:<key> placeholder tokens.

import (
	"fmt"
	"sort"
	"strings"

	"ftb-questgen/internal/spec"
)

// run builds the draft spec.
func (g *generator) run() (*spec.Spec, error) {
	g.buildGraph()

	// The target mod's own craftable items — the chapter's spine.
	var modItems []string
	for item := range g.craft {
		if strings.SplitN(item, ":", 2)[0] == g.opts.Mod {
			modItems = append(modItems, item)
		}
	}
	sort.Strings(modItems)
	if len(modItems) == 0 {
		return nil, fmt.Errorf("gen: no %s recipes in the pack scan (nothing to draft a chapter from)", g.opts.Mod)
	}
	g.stats.Items = len(modItems)
	recipes := 0
	for _, item := range modItems {
		recipes += len(g.craft[item])
	}
	g.stats.Recipes = recipes

	// --max-depth: items deeper than the cap are not quests (their whole
	// dependent subtree goes with them — depth(parent) < depth(item)).
	if g.opts.MaxDepth > 0 {
		var kept []string
		for _, item := range modItems {
			if g.depth[item] <= g.opts.MaxDepth {
				kept = append(kept, item)
			}
		}
		if len(kept) < len(modItems) {
			g.warnf("--max-depth %d dropped %d item(s) deeper than the cap", g.opts.MaxDepth, len(modItems)-len(kept))
		}
		modItems = kept
		if len(modItems) == 0 {
			return nil, fmt.Errorf("gen: --max-depth %d leaves no quests (every %s item is deeper)", g.opts.MaxDepth, g.opts.Mod)
		}
	}

	// --density: cap the mod's own quests, keeping the shape of the tree
	// (the oracle's tier-proportional pick).
	selected := modItems
	if g.opts.Density > 0 && len(modItems) > g.opts.Density {
		selected = g.pickByDensity(modItems, g.opts.Density)
		g.warnf("--density %d capped the mod's %d items to %d quests", g.opts.Density, len(modItems), len(selected))
	}
	g.stats.ModQuests = len(selected)

	// Prerequisite closure from the selected quests.
	inChapter := map[string]bool{}
	for _, item := range selected {
		inChapter[item] = true
	}
	queue := append([]string(nil), selected...)
	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		for _, dep := range g.questDepsOf(item) {
			if inChapter[dep] {
				continue
			}
			inChapter[dep] = true
			queue = append(queue, dep) // craftable prereqs expand; uncraftable have no deps
		}
	}

	// --density on the whole chapter: trim quests outside the selected
	// mod spine — prerequisites first (deepest, least-central, then by
	// name) — and drop dangling dependency edges with them. The cap is
	// exact: the spine is never trimmed below the cap.
	if g.opts.Density > 0 && len(inChapter) > g.opts.Density {
		selectedSet := map[string]bool{}
		for _, item := range selected {
			selectedSet[item] = true
		}
		var pool []string
		for item := range inChapter {
			if !selectedSet[item] {
				pool = append(pool, item)
			}
		}
		sortPrereqsForTrim(pool, g)
		drop := len(inChapter) - g.opts.Density
		if drop > len(pool) {
			drop = len(pool)
		}
		for _, item := range pool[:drop] {
			delete(inChapter, item)
		}
		g.warnf("--density %d trimmed %d prerequisite quest(s) (deepest first); their dependency edges were dropped with them",
			g.opts.Density, drop)
	}

	// A remaining cycle in the generated chapter's graph is a hard
	// generation error naming the cycle (§8 rule 5). Storage pairs
	// (mutual edges) were pruned in buildGraph, so this fires on real
	// progression loops — the crafted-cycle fixture pins it.
	if cycle := g.findCycleIn(inChapter); cycle != "" {
		// Name the cycle with the spec's quest ids (what the reviewer
		// sees in the draft).
		parts := strings.Split(cycle, " -> ")
		for i, p := range parts {
			parts[i] = questID(p)
		}
		return nil, fmt.Errorf("gen: dependency cycle in the generated chapter: %s", strings.Join(parts, " -> "))
	}

	return g.assemble(g.keysOf(inChapter)), nil
}

func (g *generator) isModItem(item string) bool {
	return strings.SplitN(item, ":", 2)[0] == g.opts.Mod
}

// questDepsOf is questDeps with ubiquitous items routed to their shared
// chapter-level quest (the routing happens at edge level: the dependent
// points at the shared quest either way, so the replacement is a no-op
// at the id level — the shared quest simply exists once and expands no
// further, which closure enforces by marking it expanded-without-deps).
func (g *generator) questDepsOf(item string) []string {
	return g.questDeps[item]
}

// keysOf returns the chapter's items in the deterministic quest order:
// depth, then centrality (most used first), then dependency count
// (widest first), then the item id in byte order.
func (g *generator) keysOf(inChapter map[string]bool) []string {
	var items []string
	for item := range inChapter {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if da, db := g.depth[a], g.depth[b]; da != db {
			return da < db
		}
		if ca, cb := g.centrality[a], g.centrality[b]; ca != cb {
			return ca > cb
		}
		if la, lb := len(g.graphDeps[a]), len(g.graphDeps[b]); la != lb {
			return la > lb
		}
		return a < b
	})
	return items
}

// pickByDensity is the oracle's pick (derive_chapter.pick, families
// dropped — §8 has no collapsing rule): keep the shape of the tree by
// taking proportionally from each depth tier, the most central items
// first; the final order is (depth, rank).
func (g *generator) pickByDensity(items []string, limit int) []string {
	rank := func(item string) string {
		return fmt.Sprintf("%06d.%06d.%s", 1_000_000-g.centrality[item], 1_000_000-len(g.graphDeps[item]), item)
	}
	tiers := map[int][]string{}
	for _, item := range items {
		tiers[g.depth[item]] = append(tiers[g.depth[item]], item)
	}
	depths := make([]int, 0, len(tiers))
	for d := range tiers {
		depths = append(depths, d)
	}
	sort.Ints(depths)
	var chosen []string
	for _, d := range depths {
		tier := tiers[d]
		sort.Slice(tier, func(i, j int) bool { return rank(tier[i]) < rank(tier[j]) })
		share := int(float64(limit)*float64(len(tier))/float64(len(items)) + 0.5)
		if share < 1 {
			share = 1
		}
		chosen = append(chosen, tier[:min(share, len(tier))]...)
	}
	sort.Slice(chosen, func(i, j int) bool {
		a, b := chosen[i], chosen[j]
		if da, db := g.depth[a], g.depth[b]; da != db {
			return da < db
		}
		return rank(a) < rank(b)
	})
	return chosen[:min(limit, len(chosen))]
}

// sortPrereqsForTrim orders prerequisite quests for density trimming:
// deepest first (they are the most dispensable), then least central,
// then by name — deterministic.
func sortPrereqsForTrim(items []string, g *generator) {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if da, db := g.depth[a], g.depth[b]; da != db {
			return da > db
		}
		if ca, cb := g.centrality[a], g.centrality[b]; ca != cb {
			return ca < cb
		}
		return a < b
	})
}

// findCycleIn runs the cycle DFS on the induced subgraph of inChapter
// (craftable-to-craftable edges only; uncraftable nodes have no outgoing
// edges).
func (g *generator) findCycleIn(inChapter map[string]bool) string {
	sub := &generator{content: g.content, opts: g.opts}
	sub.graphDeps = map[string][]string{}
	for item := range inChapter {
		if !g.isCraftable(item) {
			continue
		}
		var deps []string
		for _, p := range g.graphDeps[item] {
			if inChapter[p] {
				deps = append(deps, p)
			}
		}
		sub.graphDeps[item] = deps
	}
	return sub.findCycle()
}

// assemble turns the ordered items into the spec's one chapter.
func (g *generator) assemble(items []string) *spec.Spec {
	// Ubiquitous items become chapter-level prerequisite quests whose own
	// chain is not expanded: they keep no dependencies even when their
	// item is craftable (§8 rule 4 — they are givens, not chains).
	ubiquitousQuests := map[string]bool{}
	for _, item := range items {
		if g.ubiquitous[item] {
			ubiquitousQuests[item] = true
		}
	}

	chapter := &spec.Chapter{
		Filename:   g.opts.Mod,
		Title:      prettify(g.opts.Mod),
		Subtitle:   "Drafted from the mod's own recipes",
		GroupTitle: strings.ToUpper(prettify(g.opts.Mod)),
	}
	quests := make([]*spec.Quest, 0, len(items))
	for i, item := range items {
		q := g.buildQuest(item, items, ubiquitousQuests)
		q.Description = []string{fmt.Sprintf("TODO:%s.%s.description", chapter.Filename, q.ID)}
		quests = append(quests, q)
		if i == 0 {
			// Chapter icon: the first quest's item (the oracle's
			// chosen[0] rule); minecraft:book when the quest's item has
			// no existence evidence.
			if g.items[item] {
				chapter.Icon = item
			} else {
				chapter.Icon = "minecraft:book"
			}
		}
	}
	g.assignRewards(quests, items)
	chapter.Quests = quests

	module := g.opts.Module
	if module == 0 {
		module = spec.DefaultModule
	}
	g.stats.Quests = len(quests)
	for _, item := range items {
		if !g.isModItem(item) {
			g.stats.Prereqs++
		}
	}

	return &spec.Spec{
		Schema:    spec.SchemaName,
		Module:    module,
		ModuleSet: true,
		Chapters:  []*spec.Chapter{chapter},
	}
}

// buildQuest builds one quest for item, wired to the other quests of the
// chapter.
func (g *generator) buildQuest(item string, items []string, ubiquitousQuests map[string]bool) *spec.Quest {
	id := questID(item)
	name := g.displayName(item)

	q := &spec.Quest{
		ID:   id,
		Icon: item,
	}
	if !g.items[item] {
		// No existence evidence (lang keys + recipe ids): checkmark
		// fallback (the oracle's non-item-node rule) and no icon — a
		// barrier block in the corner helps nobody.
		q.Icon = ""
		g.warnf("item %s has no lang key or recipe evidence in this pack; drafted as a checkmark task", item)
		q.Tasks = []*spec.Object{checkmarkTask()}
	} else {
		task := itemTask(item, g.taskCount(item), g.isCooking(item))
		q.Tasks = []*spec.Object{task}
	}

	// Subtitle templated from the display name (§8 Prose).
	switch {
	case !g.isCraftable(item):
		q.Subtitle = "Acquire: " + name
	case g.isCooking(item):
		q.Subtitle = "Smelt or cook: " + name
	default:
		q.Subtitle = "Craft or collect: " + name
	}

	// Dependencies: the chapter quests this item's chosen recipe needs.
	// A ubiquitous quest is a chapter-level given: it points at nothing
	// (§8 rule 4) even when its own item is craftable.
	var deps []string
	if !ubiquitousQuests[item] {
		seen := map[string]bool{}
		for _, dep := range g.questDepsOf(item) {
			if itemsContains(items, dep) {
				id := questID(dep)
				if !seen[id] {
					seen[id] = true
					deps = append(deps, id)
				}
			}
		}
		sort.Strings(deps)
	}
	q.Dependencies = deps
	return q
}

// displayName is the lang display name, falling back to the emitter's
// prettify rule (§8 Prose: templated from item display names).
func (g *generator) displayName(item string) string {
	if name, ok := g.content.Names[item]; ok {
		return name
	}
	return prettify(item)
}

// taskCount is the task's item count: the chosen recipe's result count
// (the player crafts what the recipe yields), 1 when the recipe says
// nothing or the item is a prerequisite.
func (g *generator) taskCount(item string) int64 {
	if r := g.chosen[item]; r != nil && r.ResultCount > 0 {
		return r.ResultCount
	}
	return 1
}

// isCooking reports whether the chosen recipe is a furnace-grade one —
// smelting, blasting, smoking or campfire cooking (§8: those chains get
// the observation reading, consume_items: false).
func (g *generator) isCooking(item string) bool {
	r := g.chosen[item]
	if r == nil {
		return false
	}
	t := r.Type
	for _, suffix := range []string{":smelting", ":blasting", ":smoking", ":campfire_cooking"} {
		if strings.HasSuffix(t, suffix) {
			return true
		}
	}
	return false
}

func itemsContains(items []string, item string) bool {
	for _, it := range items {
		if it == item {
			return true
		}
	}
	return false
}

func questID(item string) string {
	return strings.Replace(item, ":", ".", 1)
}

// prettify mirrors emit's prettify (FUQ derive_chapter's rule): strip the
// namespace, `_` → space, capitalize each word. Duplicated rather than
// imported — gen must not depend on the emit layer (§5 dependency
// direction).
func prettify(id string) string {
	path := id
	if i := strings.IndexByte(id, ':'); i >= 0 {
		path = id[i+1:]
	}
	words := strings.Split(path, "_")
	for i, w := range words {
		if w == "" {
			continue
		}
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
