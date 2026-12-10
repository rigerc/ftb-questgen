package gen

// The recipe graph: FUQ derive_chapter.py's semantics, clean-room
// (PLAN.md §0 policy, §8). The pipeline:
//
//   1. index recipes by result (gated recipes the installed pack does
//      not apply are dropped, warning);
//   2. resolve ingredients: tags follow their members (nested tags
//      included), unknown tokens WARN and drop, self-edges (a recipe
//      making an item from itself) drop;
//   3. depth = minimum over a craftable item's recipes — an item needs
//      ONE of its recipes, not the union of every way to make it — with
//      the oracle's in-stack rule (a conversion cycle reads as a root);
//   4. the chosen recipe is the cheapest alternative: fewest implied
//      depth, then fewest ingredients, then (Type, File, Jar) byte
//      order — so the pick is deterministic without heuristics;
//   5. reciprocal edges are pruned (the oracle's storage-pair rule:
//      nine nuggets make a plate and back would otherwise prop both up);
//   6. a REMAINING cycle is a hard generation error naming the cycle —
//      §8 rule 5. (Two-node cycles are storage pairs and pruned by rule
//      5; the crafted-cycle fixture uses three items for exactly this
//      reason.)
//   7. quest deps = the chosen recipe's craftable parents PLUS its
//      uncraftable prerequisites (ores, gems, mob drops — §8 rule 2),
//      with ubiquitous items routed to their shared chapter-level quest.

import (
	"fmt"
	"sort"
	"strings"

	"ftb-questgen/internal/pack"
)

// allowedGateMods are the mods a recipe may be conditioned on without the
// condition meaning "needs a mod this scan cannot see" (the oracle's
// (namespace, "minecraft", "neoforge", "forge") set; "c" is the common
// tag namespace, never a gate but kept harmless).
var allowedGateMods = map[string]bool{
	"minecraft": true, "neoforge": true, "forge": true, "c": true,
}

// buildGraph indexes and resolves everything the pipeline needs.
func (g *generator) buildGraph() {
	g.items = map[string]bool{}
	for _, id := range g.content.Items {
		g.items[id] = true
	}
	g.ubiquitous = map[string]bool{}
	list := g.opts.Ubiquitous
	if list == nil {
		list = DefaultUbiquitous
	}
	for _, id := range list {
		g.ubiquitous[id] = true
	}

	g.craft = map[string][]pack.Recipe{}
	for _, r := range g.content.Recipes { // registry-name byte order
		if r.Result == "" {
			continue
		}
		if !g.usable(r) {
			continue
		}
		g.craft[r.Result] = append(g.craft[r.Result], r)
	}

	// Per-recipe resolved ingredients, cached by recipe identity (Recipe
	// carries slices, so the cache key is its identity string).
	g.resolved = map[string][]string{}
	for _, recipes := range g.craft {
		for i := range recipes {
			r := &recipes[i]
			g.resolved[recipeKey(*r)] = g.resolveIngredients(r, r.Result)
		}
	}

	// FUQ depth: minimum over alternatives, in-stack ⇒ root. Iterated in
	// byte order: the in-stack rule makes a memoized depth depend on
	// where the recursion enters a conversion cycle (storage pairs are
	// pruned only AFTER depth, so their depths are computed through the
	// cycle), and Go map order is random while the oracle's dict order is
	// insertion = registry-byte order. Without the sort, two runs of a
	// real pack pick different quest sets — found on the pack-b-oritech
	// scan in M9, where a paint variant flipped between runs.
	g.depth = map[string]int{}
	items := make([]string, 0, len(g.craft))
	for item := range g.craft {
		items = append(items, item)
	}
	sort.Strings(items)
	for _, item := range items {
		g.depthOf(item, map[string]bool{})
	}

	// Chosen recipe per craftable item: cheapest alternative.
	g.chosen = map[string]*pack.Recipe{}
	for item, recipes := range g.craft {
		bestKey, best := "", -1
		for i := range recipes {
			r := &recipes[i]
			key := chosenKey(item, r, g.resolved[recipeKey(*r)], g)
			if best == -1 || key < bestKey {
				bestKey, best = key, i
			}
		}
		g.chosen[item] = &recipes[best]
	}

	// Graph deps (craftable parents) + reciprocal pruning.
	g.graphDeps = map[string][]string{}
	for item := range g.craft {
		parents := map[string]bool{}
		for _, p := range g.resolved[recipeKey(*g.chosen[item])] {
			if p != item && g.isCraftable(p) {
				parents[p] = true
			}
		}
		var deps []string
		for p := range parents {
			deps = append(deps, p)
		}
		sort.Strings(deps)
		g.graphDeps[item] = deps
	}
	// Graph deps (craftable parents) + reciprocal pruning. Iterated in
	// byte order with live mutation — the oracle prunes with the same
	// live-read rule, whose Python version iterates in map order
	// (nondeterministic); sorting the iteration pins the outcome: of a
	// storage pair, the byte-order-first item loses its edge and the
	// later one keeps depending on it.
	items = items[:0]
	for item := range g.graphDeps {
		items = append(items, item)
	}
	sort.Strings(items)
	for _, item := range items {
		kept := g.graphDeps[item][:0]
		for _, p := range g.graphDeps[item] {
			if !containsID(g.graphDeps[p], item) {
				kept = append(kept, p)
			}
		}
		g.graphDeps[item] = kept
	}

	// Centrality: how many craftable items are built from each one (the
	// oracle's used-by ranking, over the pruned graph).
	g.centrality = map[string]int{}
	for _, deps := range g.graphDeps {
		for _, p := range deps {
			g.centrality[p]++
		}
	}

	// Quest deps: craftable parents plus uncraftable prerequisites.
	g.questDeps = map[string][]string{}
	for item := range g.craft {
		seen := map[string]bool{}
		var deps []string
		add := func(id string) {
			if id != item && !seen[id] {
				seen[id] = true
				deps = append(deps, id)
			}
		}
		for _, p := range g.graphDeps[item] {
			add(p)
		}
		for _, p := range g.resolved[recipeKey(*g.chosen[item])] {
			if !g.isCraftable(p) {
				add(p) // uncraftable: its own prerequisite quest
			}
		}
		sort.Strings(deps)
		g.questDeps[item] = deps
	}
}

// usable reports whether a recipe applies to the installed pack: a
// recipe gated on a mod the scan has no content for (FUQ's
// required_mods rule) is skipped with a warning — it exists for another
// pack variant.
func (g *generator) usable(r pack.Recipe) bool {
	for _, mod := range r.GatedBy {
		if mod == r.Namespace || allowedGateMods[mod] || g.hasContent(mod) {
			continue
		}
		g.warnf("recipe %s (%s) requires mod %s, which has no content in this pack; skipped", r.File, r.Namespace, mod)
		return false
	}
	return true
}

func (g *generator) hasContent(mod string) bool {
	for _, ns := range g.content.Namespaces {
		if ns == mod {
			return true
		}
	}
	return false
}

func (g *generator) isCraftable(id string) bool {
	_, ok := g.craft[id]
	return ok
}

// depthOf computes FUQ's family-free depth: min over the item's recipes
// of (1 + max(parent depths)), where only craftable parents count and an
// item already on the recursion stack reads as a root (conversion
// cycles). Memoized; the stack map is per top-level call.
func (g *generator) depthOf(item string, stack map[string]bool) int {
	if d, ok := g.depth[item]; ok {
		return d
	}
	if stack[item] {
		return 0 // conversion cycle: the oracle treats it as a root
	}
	stack[item] = true
	defer delete(stack, item)
	best := -1
	for i := range g.craft[item] {
		r := &g.craft[item][i]
		cost := 0
		for _, p := range g.resolved[recipeKey(*r)] {
			if p != item && g.isCraftable(p) {
				if c := g.depthOf(p, stack) + 1; c > cost {
					cost = c
				}
			}
		}
		if best == -1 || cost < best {
			best = cost
		}
	}
	if best < 0 {
		best = 0
	}
	g.depth[item] = best
	return best
}

// recipeKey is a recipe's identity string (Recipe carries slices, so it
// is not a valid map key).
func recipeKey(r pack.Recipe) string {
	return strings.Join([]string{r.Jar, r.File, r.Type, r.Result}, "\x00")
}

// chosenKey is the deterministic recipe-preference key: implied depth
// (the min-over-alternatives cost of this recipe), then ingredient
// count, then type, file and provenance jar in byte order. The implied
// depth keeps the oracle's "cheapest recipe" semantics without
// heuristics.
func chosenKey(item string, r *pack.Recipe, resolved []string, g *generator) string {
	cost := 0
	for _, p := range resolved {
		if p != item && g.isCraftable(p) {
			if c := g.depth[p] + 1; c > cost {
				cost = c
			}
		}
	}
	return fmt.Sprintf("%04d.%03d.%s.%s.%s", cost, len(resolved), r.Type, r.File, r.Jar)
}

// resolveIngredients turns a recipe's ingredient tokens into the item
// ids the graph links: tags follow their members (nested tags included,
// depth-bounded), unknown tokens warn and drop, self-ingredients drop.
// The result is sorted and de-duplicated.
func (g *generator) resolveIngredients(r *pack.Recipe, result string) []string {
	seen := map[string]bool{}
	var items []string
	var walk func(tokens []string, depth int)
	walk = func(tokens []string, depth int) {
		if depth > 8 {
			return // tag recursion bound
		}
		for _, tok := range tokens {
			if strings.HasPrefix(tok, "#") {
				tag := tok[1:]
				members, ok := g.content.Tags[tag]
				if !ok {
					g.warnf("recipe %s: tag %s is not defined in this pack; ingredient dropped", r.File, tag)
					continue
				}
				walk(members, depth+1)
				continue
			}
			if tok == result {
				continue // a family made from itself is a swap
			}
			if !g.items[tok] {
				g.warnf("recipe %s: ingredient %s is not a known item in this pack; dropped", r.File, tok)
				continue
			}
			if !seen[tok] {
				seen[tok] = true
				items = append(items, tok)
			}
		}
	}
	walk(r.Ingredients, 0)
	sort.Strings(items)
	return items
}

// findCycle returns a cycle in the pruned dependency graph as a path
// "a -> b -> … -> a", or "" when the graph is acyclic. DFS with three
// colors, nodes in byte order (deterministic).
func (g *generator) findCycle() string {
	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := map[string]int{}
	var stack []string
	items := make([]string, 0, len(g.graphDeps))
	for item := range g.graphDeps {
		items = append(items, item)
	}
	sort.Strings(items)
	var visit func(item string) string
	visit = func(item string) string {
		color[item] = gray
		stack = append(stack, item)
		for _, p := range g.graphDeps[item] {
			switch color[p] {
			case gray:
				start := 0
				for i, n := range stack {
					if n == p {
						start = i
						break
					}
				}
				return strings.Join(append(append([]string{}, stack[start:]...), p), " -> ")
			case white:
				if c := visit(p); c != "" {
					return c
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[item] = black
		return ""
	}
	for _, item := range items {
		if color[item] == white {
			if c := visit(item); c != "" {
				return c
			}
		}
	}
	return ""
}

func containsID(xs []string, id string) bool {
	for _, x := range xs {
		if x == id {
			return true
		}
	}
	return false
}
