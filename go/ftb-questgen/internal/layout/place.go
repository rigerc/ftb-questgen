package layout

import "sort"

// Placement of a chapter's quests from their dependency graph, mirroring the
// canonical skill's layout_fix.py (tiers_of + relayout) — the tiered scheme
// that is now the oracle's canonical placement. There is no layout_fix.py in
// the worktree snapshot at all.
//
// The shape comes from the graph, which is a fact about the progression
// rather than an authoring choice (layout_fix.py's own rationale):
//
//	tier    longest-path depth from the chapter's roots (dependencies define
//	        the order; a quest sits one tier after its deepest parent)
//	column  the tier — progression reads left to right
//	row     position within the tier, ordered by where the quest was before
//	        (y, then x, then document order) so a re-placement moves as
//	        little as possible; the tier is centred on y, and barycenter
//	        sweeps pull each quest toward its parents' (then children's) row
//	        positions so dependency lines run mostly parallel
//
// Deterministic by construction: document order everywhere, ties broken by
// stable indices, no map iteration in the output (AGENTS.md #5). Same input
// bytes → same coordinates, exactly as layout_fix.py promises.
//
// Every edge in the output spans 1–2 columns (or more where a tier-skipping
// dependency genuinely needs it), which is what drops the L9 crossings the
// oracle measures. Callers relayouting a chapter should skip chapters with
// `default_hide_dependency_lines: true` — no lines are drawn, so geometry
// cannot mislead anyone (layout_fix.py skips them; the same rule as the L9/L10
// gate). Writing coordinates into a book is the emitter's job (M4); Place
// only computes them.
//
// The parity goldens in place_test.go were produced by running the canonical
// layout_fix.relayout() on the same chapters (2026-12-10); Place must
// reproduce them exactly.

// Tiers returns the longest-path tier per node id (cycle-safe: a back edge
// counts as 0 — the R6 lint flags cycles; layout lays them out flat instead
// of hanging). Mirrors layout_fix.py::tiers_of.
func Tiers(nodes []Node) map[string]int {
	ids := nodeIDs(nodes)
	parents := make(map[string][]string, len(nodes))
	for _, n := range nodes {
		for _, d := range n.Deps {
			if _, inChapter := ids[d]; inChapter {
				parents[n.ID] = append(parents[n.ID], d)
			}
		}
	}
	tier := make(map[string]int, len(nodes))
	inProgress := make(map[string]bool)

	var depth func(qid string) int
	depth = func(qid string) int {
		if t, ok := tier[qid]; ok {
			return t
		}
		if inProgress[qid] { // cycle — lay out flat
			return -1
		}
		inProgress[qid] = true
		best := -1
		for _, p := range parents[qid] {
			if d := depth(p); d > best {
				best = d
			}
		}
		delete(inProgress, qid)
		tier[qid] = best + 1
		return tier[qid]
	}
	for _, n := range nodes {
		depth(n.ID)
	}
	return tier
}

// Place computes the tiered coordinates for every node, in input order.
// spacing is the grid spacing (the oracle's default is DefaultSpacing = 1.5).
// External dependencies (pointing outside the chapter) create no tier of
// their own — only in-chapter parents count, as in layout_fix.py.
func Place(nodes []Node, spacing float64) []Placement {
	if len(nodes) == 0 {
		return nil
	}
	if spacing <= 0 {
		spacing = DefaultSpacing
	}

	ids := nodeIDs(nodes)
	parents := map[string][]string{}
	for _, n := range nodes {
		for _, d := range n.Deps {
			if _, inChapter := ids[d]; inChapter {
				parents[n.ID] = append(parents[n.ID], d)
			}
		}
	}
	children := map[string][]string{}
	for _, n := range nodes {
		for _, p := range parents[n.ID] {
			children[p] = append(children[p], n.ID)
		}
	}
	tier := Tiers(nodes)

	// Row order inside a tier: where the quest sits today (y, x, document
	// order), so a re-run shuffles as little as possible.
	order := make([]int, len(nodes))
	for i := range order {
		order[i] = i
	}
	yOf := func(n Node) float64 {
		if n.HasXY {
			return n.Y
		}
		return 0
	}
	xOf := func(n Node) float64 {
		if n.HasXY {
			return n.X
		}
		return 0
	}
	sort.SliceStable(order, func(a, b int) bool {
		ia, ib := order[a], order[b]
		ta, tb := tier[nodes[ia].ID], tier[nodes[ib].ID]
		if ta != tb {
			return ta < tb
		}
		if yOf(nodes[ia]) != yOf(nodes[ib]) {
			return yOf(nodes[ia]) < yOf(nodes[ib])
		}
		if xOf(nodes[ia]) != xOf(nodes[ib]) {
			return xOf(nodes[ia]) < xOf(nodes[ib])
		}
		return ia < ib
	})
	byTier := map[int][]int{}
	for _, i := range order {
		t := tier[nodes[i].ID]
		byTier[t] = append(byTier[t], i)
	}
	tiers := sortedTierKeys(byTier)

	// Barycenter sweeps: pull each quest toward its parents' (then
	// children's) row positions so dependency lines run mostly parallel
	// instead of fanning across the tier — the same layered-layout heuristic
	// the FUQ validator credits for 19 crossings going to 0.
	for sweep := 0; sweep < 4; sweep++ {
		downward := sweep%2 == 0
		seq := append([]int(nil), tiers...)
		if !downward {
			reverseInts(seq)
		}
		for _, t := range seq {
			nbrs := parents
			if !downward {
				nbrs = children
			}
			anchorT := t - 1
			if !downward {
				anchorT = t + 1
			}
			if _, hasAnchor := byTier[anchorT]; !hasAnchor {
				if _, hasSelf := byTier[t]; !hasSelf {
					continue
				}
			}
			anchorRows := map[string]int{}
			if rows, ok := byTier[anchorT]; ok {
				for row, i := range rows {
					anchorRows[nodes[i].ID] = row
				}
			}
			rows := byTier[t]
			keyA := make([]float64, len(rows))
			keyB := make([]int, len(rows))
			for row, i := range rows {
				qid := nodes[i].ID
				var sum float64
				var anchors int
				for _, n := range nbrs[qid] {
					if r, ok := anchorRows[n]; ok {
						sum += float64(r)
						anchors++
					}
				}
				if anchors > 0 {
					keyA[row] = sum / float64(anchors)
				} else {
					keyA[row] = float64(row)
				}
				keyB[row] = row // stable tiebreak: keep today's order
			}
			sort.SliceStable(rows, func(a, b int) bool {
				if keyA[a] != keyA[b] {
					return keyA[a] < keyA[b]
				}
				return keyB[a] < keyB[b]
			})
		}
	}

	// Column x positions: a tier starts where the previous one ended, plus a
	// gap wide enough that diagonal edges clear the sibling rows of both
	// tiers.
	colX := map[int]float64{}
	x := 0.0
	for pos, t := range tiers {
		colX[t] = x
		if pos+1 < len(tiers) {
			next := tiers[pos+1]
			fan := 0.35 * float64(maxInt(len(byTier[t])-1, len(byTier[next])-1))
			x += maxF(spacing, fan)
		}
	}

	out := make([]Placement, len(nodes))
	for _, t := range tiers {
		rows := byTier[t]
		offset := float64(len(rows)-1) / 2
		for row, i := range rows {
			out[i] = Placement{ID: nodes[i].ID, X: colX[t], Y: (float64(row) - offset) * spacing}
		}
	}
	return out
}

func sortedTierKeys(byTier map[int][]int) []int {
	keys := make([]int, 0, len(byTier))
	for t := range byTier {
		keys = append(keys, t)
	}
	sort.Ints(keys)
	return keys
}

func reverseInts(s []int) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
