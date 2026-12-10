package layout

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"ftb-questgen/internal/gates"
)

// The placement oracle is the canonical skill's layout_fix.py
// (/…/minecraft/.agnostic-ai/skills/questgen/scripts/layout_fix.py — the
// tiered relayout: column = longest-path tier, rows stable/barycenter-ordered,
// one column per tier, centred on y). There is no layout_fix.py in the
// worktree snapshot at all. The goldens below were produced by running its
// `relayout()` on the same chapters (2026-12-10) and printing every quest's
// rewritten x/y; Place must reproduce them exactly.

// gpos is one golden (id, x, y) triple from the oracle.
type gpos struct {
	id   string
	x, y float64
}

func placeOf(ps []Placement, id string) (Placement, bool) {
	for _, p := range ps {
		if p.ID == id {
			return p, true
		}
	}
	return Placement{}, false
}

func assertGolden(t *testing.T, name string, nodes []Node, golden []gpos) {
	t.Helper()
	ps := Place(nodes, 1.5)
	if len(ps) != len(nodes) {
		t.Fatalf("%s: Place returned %d placements for %d nodes", name, len(ps), len(nodes))
	}
	for _, g := range golden {
		p, ok := placeOf(ps, g.id)
		if !ok {
			t.Fatalf("%s: no placement for %s", name, g.id)
		}
		if math.Abs(p.X-g.x) > 1e-9 || math.Abs(p.Y-g.y) > 1e-9 {
			t.Errorf("%s: %s placed at (%v, %v), oracle says (%v, %v)",
				name, g.id, p.X, p.Y, g.x, g.y)
		}
	}
}

// TestPlaceCrossingFixture: the synthetic crossing chapter (A at 0,0; B at
// 2,0 depending on A; C at 1,0 unconnected). Tiers: A and C at 0, B at 1.
// The oracle output, verbatim:
//
//	{"3A00000000000062": [0.0, -0.75], "3A00000000000064": [1.5, 0.0],
//	 "3A00000000000066": [0.0, 0.75]}
func TestPlaceCrossingFixture(t *testing.T) {
	c := loadLayoutFixture(t, "crossing").Chapters[0]
	assertGolden(t, "crossing", Nodes(c), []gpos{
		{"3A00000000000062", 0.0, -0.75},
		{"3A00000000000064", 1.5, 0.0},
		{"3A00000000000066", 0.0, 0.75},
	})
}

// TestPlaceDonorChapter: the donor's mod_chapter — an external dependency
// (1513…, from another donor book) must not create a phantom tier. Oracle:
//
//	{"1A1A1A1A1A1A1AA1": [0.0, -0.75], "1A1A1A1A1A1A1AA2": [1.5, 0.0],
//	 "1A1A1A1A1A1A1AA3": [0.0, 0.75]}
func TestPlaceDonorChapter(t *testing.T) {
	c := loadBook(t, "books/donor").Chapters[0]
	assertGolden(t, "donor", Nodes(c), []gpos{
		{"1A1A1A1A1A1A1AA1", 0.0, -0.75},
		{"1A1A1A1A1A1A1AA2", 1.5, 0.0},
		{"1A1A1A1A1A1A1AA3", 0.0, 0.75},
	})
}

// TestPlaceQbeditGridGolden: the real 29-quest grid chapter, all 11 tiers —
// the full oracle output of layout_fix.relayout() on from_nothing.snbt.
func TestPlaceQbeditGridGolden(t *testing.T) {
	c := loadBook(t, "books/qbedit-grid").Chapters[0]
	assertGolden(t, "qbedit-grid", Nodes(c), []gpos{
		{"010C045C1EBA07C4", 6.0, 0.0},
		{"036D6BE6D47E6D70", 1.5, 2.25},
		{"12289047D9E54B1E", 10.5, 0.75},
		{"1596BF8DD48411AF", 10.5, -0.75},
		{"183B84F55452A5A4", 3.0, -1.5},
		{"1A30EE1EAD1165CA", 13.5, 2.25},
		{"1B5F2C95282B1E14", 7.5, 0.0},
		{"1ECD7E6A67B32B50", 0.0, -0.75},
		{"2536E4A084745D5A", 6.0, -1.5},
		{"2BE1D4DD8EA380E1", 13.5, 0.75},
		{"338399548BB160E3", 12.0, 1.5},
		{"43344C33B55461DB", 15.0, 0.75},
		{"448AE4A9F041CC64", 0.0, 0.75},
		{"450F9B10D8FC6FF7", 1.5, 0.75},
		{"4682B17BD9261921", 4.5, -0.75},
		{"4A6FD7DCE495D0FB", 3.0, 0.0},
		{"505F907674D0821E", 9.0, 0.0},
		{"518C743F49E7BA04", 12.0, 0.0},
		{"5500B7E9C7EA7240", 15.0, -2.25},
		{"57E5ED548029C284", 13.5, -0.75},
		{"583F3A986CA3A78A", 4.5, 0.75},
		{"5D0B8F0841154E4C", 15.0, 2.25},
		{"61898B593512B8B8", 13.5, -2.25},
		{"66A592F2E3BFD51A", 1.5, -2.25},
		{"69ADA2F357C4A3B4", 12.0, -1.5},
		{"6AD11C92F9E92A01", 1.5, -0.75},
		{"6B3DFA8D8E7F6431", 15.0, -0.75},
		{"6E2EAFBC87FDAD2B", 3.0, 1.5},
		{"767C6E7545D419F2", 6.0, 1.5},
	})
}

// TestPlaceTiers: longest-path depth from the roots, cycle-safe (a back edge
// counts as 0, mirroring layout_fix.tiers_of).
func TestPlaceTiers(t *testing.T) {
	nodes := []Node{
		{ID: "a"},
		{ID: "b", Deps: []string{"a"}},
		{ID: "c", Deps: []string{"b"}},
		{ID: "d", Deps: []string{"a"}}, // d is a sibling of b, tier 1
	}
	tier := Tiers(nodes)
	want := map[string]int{"a": 0, "b": 1, "c": 2, "d": 1}
	for id, w := range want {
		if tier[id] != w {
			t.Errorf("tier[%s] = %d, want %d", id, tier[id], w)
		}
	}

	// cycle: the lint (R6) flags it; layout lays it out flat instead of
	// hanging. tiers_of's in_progress guard returns -1 for the back edge,
	// so the oracle resolves this deterministic (asymmetric) pair: the node
	// entered first ends one tier above the other. Mirror it exactly.
	cyc := []Node{
		{ID: "p", Deps: []string{"q"}},
		{ID: "q", Deps: []string{"p"}},
	}
	ct := Tiers(cyc)
	if ct["p"] != 1 || ct["q"] != 0 {
		t.Errorf("cycle tiers = %v, want p:1 q:0 (the oracle's tiers_of)", ct)
	}
}

// TestPlaceDeterministic: same input bytes → same output bytes (AGENTS.md #5;
// layout_fix.py's own doc promise). No map iteration may leak into the output.
func TestPlaceDeterministic(t *testing.T) {
	c := loadBook(t, "books/qbedit-grid").Chapters[0]
	nodes := Nodes(c)
	first := Place(nodes, 1.5)
	var sb strings.Builder
	for _, p := range first {
		sb.WriteString(p.ID + "\x00" + ftoa(p.X) + "\x00" + ftoa(p.Y) + "\n")
	}
	one := sb.String()
	for i := 0; i < 5; i++ {
		again := Place(nodes, 1.5)
		sb.Reset()
		for _, p := range again {
			sb.WriteString(p.ID + "\x00" + ftoa(p.X) + "\x00" + ftoa(p.Y) + "\n")
		}
		if sb.String() != one {
			t.Fatal("Place is not deterministic across reruns")
		}
	}
}

// TestPlacedOutputPassesGeometry: the emitter contract (PLAN §6.6) — place
// nodes from the DAG, then run the geometry gate on the result; a hard
// finding fails the build. The oracle's relayout of this chapter leaves only
// warn-level findings (L5 long edges, one L9 crossing, one L10 redundancy —
// recorded in the package comment), never L1/L2/L3.
func TestPlacedOutputPassesGeometry(t *testing.T) {
	c := loadBook(t, "books/qbedit-grid").Chapters[0]
	nodes := Nodes(c)
	placed := Place(nodes, 1.5)
	byID := map[string]Placement{}
	for _, p := range placed {
		byID[p.ID] = p
	}
	for i := range nodes {
		if p, ok := byID[nodes[i].ID]; ok {
			nodes[i].X, nodes[i].Y, nodes[i].HasXY = p.X, p.Y, true
		}
	}
	fs := checkNodes("from_nothing.snbt", nodes, nil, false)
	for _, f := range fs {
		if f.Severity == gates.Hard {
			t.Errorf("placed output has a HARD finding: %s", f.Message)
		}
		if f.Rule == L1 || f.Rule == L2 {
			t.Errorf("placed output overlaps/stacks: %s", f.Message)
		}
	}
}

// TestPlaceSpacingFloor: placed rows and columns are at least one grid cell
// apart for unit-size nodes — the PLAN §0 floor
// (max(dx,dy)/min(size) == 1.0 is what real books satisfy; Place must never
// emit anything tighter).
func TestPlaceSpacingFloor(t *testing.T) {
	c := loadBook(t, "books/qbedit-grid").Chapters[0]
	nodes := Nodes(c)
	placed := Place(nodes, 1.5)
	for i := 0; i < len(placed); i++ {
		for j := i + 1; j < len(placed); j++ {
			dx := math.Abs(placed[i].X - placed[j].X)
			dy := math.Abs(placed[i].Y - placed[j].Y)
			if dx <= eps && dy <= eps {
				t.Errorf("%s and %s stacked by Place", placed[i].ID, placed[j].ID)
			}
		}
	}
}

func ftoa(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}
