// Package progression is the Questlog requirement graph (QUESTLOG-PLAN.md §6
// Q4): spec `dependencies` lowered to successor-side `quest_complete`
// requirements, cycle detection over the resulting graph, and reachability
// from the cycle-free roots.
//
// It deliberately works on a plain node/dependency set as well as on a spec,
// so the QL5/QL6 gates can rebuild the same analysis from an emitted staging
// tree and reuse the results instead of re-implementing the graph rules. The
// graph is a pure function of its inputs: nodes are document-ordered, errors
// are emitted in that order, and no map iteration shapes a result
// (AGENTS.md #5).
//
// Direction: Deps[q] lists the quests q requires. That is the requirement
// edge direction Questlog stores (the successor names its prerequisites in
// `requirements`). Reachability starts from the roots (quests with no
// requirements) and repeatedly unlocks quests whose prerequisites are all
// already available — a node in, or downstream of, a cycle never becomes
// available, which is exactly the "unreachable from cycle-free roots" report
// QL6 needs.
package progression

import (
	"fmt"
	"strings"

	"ftb-questgen/internal/spec"
)

// QuestID maps a spec chapter stem and a spec-local quest id to the full
// Questlog id (QUESTLOG-PLAN.md §3: the file path is the id).
func QuestID(chapterStem, specID string) string {
	return "questlog:" + chapterStem + "/" + specID
}

// ChapterID maps a chapter stem to its Questlog chapter id.
func ChapterID(stem string) string {
	return "questlog:" + stem
}

// Graph is one analyzed requirement graph.
type Graph struct {
	// Nodes are the quest ids in document order.
	Nodes []string
	// Deps maps a quest id to the quest ids it requires, in authored order
	// and de-duplicated. Every node has an entry (possibly empty).
	Deps map[string][]string
	// Roots are the quests with no requirements, in document order.
	Roots []string
	// Reachable and Unreachable partition Nodes: a quest is reachable when
	// every prerequisite chain ends at a root without passing through a
	// cycle. They are in document order.
	Reachable   []string
	Unreachable []string
	// Cycles are the dependency cycles found, each as a path without the
	// repeated closing node (e.g. ["a", "b"] means a -> b -> a). FormatCycles
	// renders them. A cycle is a hard error at emit; the graph still carries
	// them so a lint can report every one instead of stopping at the first.
	Cycles [][]string
}

// Acyclic reports whether the graph has no dependency cycles.
func (g *Graph) Acyclic() bool { return len(g.Cycles) == 0 }

// Analyze builds and analyzes a graph from document-ordered nodes and their
// dependency edges. Unknown dependency targets and duplicate nodes are
// errors naming the quests involved; cycles are returned in g.Cycles so the
// caller decides whether they are fatal (emit) or findings (lint).
func Analyze(nodes []string, deps map[string][]string) (*Graph, error) {
	known := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		if n == "" {
			return nil, fmt.Errorf("progression: empty quest id")
		}
		if known[n] {
			return nil, fmt.Errorf("progression: quest id %q appears twice", n)
		}
		known[n] = true
	}

	g := &Graph{
		Nodes: append([]string(nil), nodes...),
		Deps:  make(map[string][]string, len(nodes)),
	}
	for _, n := range nodes {
		seen := make(map[string]bool, len(deps[n]))
		g.Deps[n] = []string{}
		for _, d := range deps[n] {
			if !known[d] {
				return nil, fmt.Errorf("quest %q requires %q, which is not a quest of the spec", n, d)
			}
			if seen[d] {
				continue
			}
			seen[d] = true
			g.Deps[n] = append(g.Deps[n], d)
		}
	}

	for _, n := range nodes {
		if len(g.Deps[n]) == 0 {
			g.Roots = append(g.Roots, n)
		}
	}
	g.Cycles = findCycles(nodes, g.Deps)
	g.computeReachability()
	return g, nil
}

// FromSpec lowers a Questlog spec's `dependencies` (spec-local quest ids)
// into full Questlog ids and analyzes the result. Cross-chapter dependencies
// are allowed: a quest_complete requirement carries a full id, so the
// loader resolves it like a same-chapter edge (the QL4 scope decision).
func FromSpec(sp *spec.Spec) (*Graph, error) {
	if sp == nil {
		return nil, fmt.Errorf("progression: nil spec")
	}

	var nodes []string
	idOf := make(map[string]string)
	chapterOf := make(map[string]string)
	for _, c := range sp.Chapters {
		for _, q := range c.Quests {
			if prev, dup := chapterOf[q.ID]; dup {
				return nil, fmt.Errorf("quest id %q is used by two quests (chapters %q and %q)", q.ID, prev, c.Filename)
			}
			full := QuestID(c.Filename, q.ID)
			idOf[q.ID] = full
			chapterOf[q.ID] = c.Filename
			nodes = append(nodes, full)
		}
	}

	deps := make(map[string][]string, len(nodes))
	for _, c := range sp.Chapters {
		for _, q := range c.Quests {
			full := idOf[q.ID]
			for _, d := range q.Dependencies {
				target, ok := idOf[d]
				if !ok {
					return nil, fmt.Errorf("quest %q requires %q, which is not a quest of the spec", full, d)
				}
				deps[full] = append(deps[full], target)
			}
		}
	}
	return Analyze(nodes, deps)
}

// FormatCycles renders cycles as deterministic "a -> b -> a" strings, one
// per cycle, in discovery order.
func FormatCycles(cycles [][]string) []string {
	out := make([]string, len(cycles))
	for i, c := range cycles {
		if len(c) == 0 {
			continue
		}
		path := append(append([]string(nil), c...), c[0])
		out[i] = strings.Join(path, " -> ")
	}
	return out
}

// findCycles is a three-state depth-first search in document order. A back
// edge closes a cycle; the same cycle can be found from several starts, so
// cycles are de-duplicated by a rotation-independent key.
func findCycles(nodes []string, deps map[string][]string) [][]string {
	const (
		white = 0
		grey  = 1
		black = 2
	)
	state := make(map[string]int, len(nodes))
	var stack []string
	var cycles [][]string
	seen := make(map[string]bool)

	var visit func(string)
	visit = func(n string) {
		state[n] = grey
		stack = append(stack, n)
		for _, d := range deps[n] {
			switch state[d] {
			case grey:
				start := 0
				for i, s := range stack {
					if s == d {
						start = i
						break
					}
				}
				cycle := append([]string(nil), stack[start:]...)
				key := cycleKey(cycle)
				if !seen[key] {
					seen[key] = true
					cycles = append(cycles, cycle)
				}
			case white:
				visit(d)
			}
		}
		stack = stack[:len(stack)-1]
		state[n] = black
	}

	for _, n := range nodes {
		if state[n] == white {
			visit(n)
		}
	}
	return cycles
}

// cycleKey rotates a cycle so it starts at its lexicographically smallest
// node, making two discoveries of the same cycle compare equal.
func cycleKey(cycle []string) string {
	if len(cycle) == 0 {
		return ""
	}
	min := 0
	for i := 1; i < len(cycle); i++ {
		if cycle[i] < cycle[min] {
			min = i
		}
	}
	rot := append(append([]string(nil), cycle[min:]...), cycle[:min]...)
	return strings.Join(rot, "\x00")
}

// computeReachability unlocks quests from the zero-dependency roots. A cycle
// never unlocks, so its members and every quest requiring one stay
// unreachable — the QL6 report.
func (g *Graph) computeReachability() {
	available := make(map[string]bool, len(g.Nodes))
	for _, n := range g.Nodes {
		if len(g.Deps[n]) == 0 {
			available[n] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, n := range g.Nodes {
			if available[n] {
				continue
			}
			ok := true
			for _, d := range g.Deps[n] {
				if !available[d] {
					ok = false
					break
				}
			}
			if ok {
				available[n] = true
				changed = true
			}
		}
	}
	for _, n := range g.Nodes {
		if available[n] {
			g.Reachable = append(g.Reachable, n)
		} else {
			g.Unreachable = append(g.Unreachable, n)
		}
	}
}
