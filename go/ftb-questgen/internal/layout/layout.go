// Package layout implements the geometry gate and the DAG→coordinates
// placement for FTB Quests chapters (M3 of PLAN.md §5, §7).
//
// It is a library — the `layout` subcommand wiring comes later. Findings use
// the shared gates.Finding type, whose rules continue the lint numbering:
// L1, L2, … exactly as the Python oracle prints them.
//
// # Oracle mapping (per rule)
//
// The reference behavior is the Python skill's layout scripts, read as
// reference and never ported as code (PLAN.md §0, §13). Two versions exist:
//
//   - CANONICAL: /…/minecraft/.agnostic-ai/skills/questgen/scripts/ —
//     layout_check.py with the FUQ-derived L9/L10 rules and layout_fix.py
//     (the tiered relayout that is now the skill's canonical placement).
//   - SNAPSHOT: this repo's skill/scripts/layout_check.py — predates the FUQ
//     refactor (no L9/L10) and has no layout_fix.py at all.
//
// Every rule below mirrors the CANONICAL copy (script + function):
//
//	L1  overlap        layout_check.py::_overlaps      (hard)
//	L2  stacked        layout_check.py::_stacked       (hard)
//	L3  out of bounds  layout_check.py::_out_of_bounds (hard)
//	L4  orphan         layout_check.py, findings() orphan section (warn)
//	L5  long edge      layout_check.py::_edge_lengths  (warn)
//	L6  title overflow — DEFERRED: off by default in the oracle and not
//	                   geometry; needs the lang-title lookup wired in
//	L7  missing icon   — DEFERRED: needs the pack jar item index and a
//	                   --mods dir; not geometry
//	L8  image adrift   layout_check.py, findings() image section (warn)
//	L9  line under     layout_check.py::_passes_under / _line_findings
//	    node           (ported upstream from FUQ validate.py
//	                   check_layout; absent from the SNAPSHOT)   (warn)
//	L10 redundant dep  layout_check.py::_implied_by_siblings /
//	                   _line_findings (FUQ validate.py; absent from the
//	                   SNAPSHOT)                                  (warn)
//
// Placement mirrors layout_fix.py::tiers_of + relayout (tier = longest-path
// depth from the roots, one column per tier, rows stable / barycenter-ordered
// toward the parents, tier centred on y, column gap grows with the fan width).
// See place.go.
//
// # Deltas from the oracle (the document model is exact where the regex
// parser cannot be)
//
//   - Decorative entries are recognized structurally: any entry of the
//     chapter's images/quests lists carrying an image field. The oracle
//     detects them by a 3-tab `image:` regex over 2-tab blocks — the same
//     set for real books, where both live at list-entry depth.
//   - quest_links entries are NOT nodes. The oracle's 2-tab block regex
//     cannot distinguish them from quests and would count them; they
//     reference quests of other chapters and carry no in-chapter edges.
//   - Quests with a non-empty normalized id are nodes. The oracle's
//     `[0-9A-F]{16}` regex silently skips lowercase-hex ids (it would treat
//     such a quest as nonexistent); the document model does not.
//   - `default_hide_dependency_lines` is read as a parsed boolean (true or
//     1b); the oracle matches the literal text `…: true`. Real books write
//     true.
//   - Missing x/y: the oracle treats a coordinate as None and skips geometry
//     for that node while still orphan-checking it; here hasXY is false.
//     Placement falls back to 0 for ordering, as layout_fix does.
//   - size 0 or missing falls back to 1.0, mirroring the oracle's
//     `size or 1.0`.
//   - Message text reproduces the oracle's wording; numbers render with
//     Python %g semantics (6 significant digits) and strings with Python
//     !r quoting where the oracle uses it (L8). Rule ids/severity/file/
//     subjects are the machine-readable parity surface.
//
// Not ported from the oracle CLI: --max-overlaps demotion (a CLI tolerance
// knob, not a rule), --json (findings are data here).
//
// All functions are deterministic: document order everywhere, no map
// iteration in output, no clock, no randomness (AGENTS.md #5).
package layout

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/gates"
	"ftb-questgen/internal/snbt"
)

// The layout rule ids, continuing the gates numbering (L1, L2, …) exactly as
// the Python oracle labels its findings.
const (
	L1  gates.Rule = "L1"  // overlap
	L2  gates.Rule = "L2"  // stacked
	L3  gates.Rule = "L3"  // out of bounds
	L4  gates.Rule = "L4"  // orphan
	L5  gates.Rule = "L5"  // long edge
	L8  gates.Rule = "L8"  // decorative image adrift
	L9  gates.Rule = "L9"  // line under node
	L10 gates.Rule = "L10" // redundant dependency
)

// The oracle's thresholds (canonical layout_check.py constants).
const (
	// eps is the oracle's EPS: exact-equality slack for coordinate compares.
	eps = 1e-6

	// OverlapLimit is the fraction of the smaller node's size below which
	// two boxes overlap in an axis. Real books space nodes exactly one grid
	// cell apart (PLAN §0: max(dx,dy)/min(size) == 1.0), so only spacing
	// well inside that fires — touching neighbours never do.
	OverlapLimit = 0.75

	// DefaultMargin is the L3/L8 content-bbox margin (the oracle's --margin
	// default): a node or image separated from the chapter's other content
	// by more than this many units is flagged.
	DefaultMargin = 20.0

	// iconClearance and lineInterior are the L9 constants ported from FUQ
	// validate.py via layout_check.py: how close to an unrelated node's
	// centre a dependency line may pass, and how far along the line to look
	// (both ends are anchored to a quest; only the middle is ambiguous).
	iconClearance = 0.55
	lineInterior0 = 0.08
	lineInterior1 = 0.92

	// longEdgeFactor is the L5 limit: a dependency line longer than this
	// multiple of the chapter's median edge length reads as spaghetti.
	longEdgeFactor = 3.0

	// DefaultSpacing is layout_fix.py's default grid spacing.
	DefaultSpacing = 1.5
)

// Node is one layout node — a chapter quest, minus decorative image entries.
// Coordinates are the quest's current position (0 when absent; HasXY false),
// which the row ordering uses to keep a re-placement close to the original.
type Node struct {
	ID    string
	X, Y  float64
	HasXY bool
	Size  float64  // box size; 0 → 1.0 via size(), mirroring the oracle
	Deps  []string // dependency ids as written; external, duplicate and self deps are filtered inside
}

// size returns the node's box size, mirroring the oracle's `size or 1.0`
// fallback (missing or 0 → 1.0).
func (n Node) size() float64 {
	if n.Size != 0 {
		return n.Size
	}
	return 1.0
}

// Placement is one placed node: the coordinates Place assigns it.
type Placement struct {
	ID   string
	X, Y float64
}

// nodeFromDoc extracts one quest's layout node view from its parsed
// compound. Decorative entries (carrying an image field) return ok=false.
func nodeFromDoc(doc *snbt.Compound) (n Node, ok bool) {
	if _, isDecor := doc.Get("image"); isDecor {
		return Node{}, false
	}
	rawID, hasID := scalarStringField(doc, "id")
	if !hasID || normalizeID(rawID) == "" {
		return Node{}, false // "-" / "#…" / missing: the oracle skips these too
	}
	n.ID = normalizeID(rawID)
	n.X = scalarFloat(doc, "x")
	n.Y = scalarFloat(doc, "y")
	_, hasX := doc.Get("x")
	_, hasY := doc.Get("y")
	n.HasXY = hasX && hasY
	n.Size = scalarFloat(doc, "size")
	if n.Size == 0 {
		n.Size = 1 // `size or 1.0`
	}
	if v, hasDeps := doc.Get("dependencies"); hasDeps {
		if list, isList := v.(*snbt.List); isList {
			for i := range list.Items {
				if s, isScalar := list.Items[i].Value.(*snbt.Scalar); isScalar && s.Kind == snbt.KindString {
					if d := s.Text(); d != n.ID {
						n.Deps = append(n.Deps, d)
					}
				}
			}
		}
	}
	return n, true
}

// normalizeID maps FTB's "no id" forms to "": a bare "-" or a "#..."-prefixed
// value (book.ID()'s rule, mirrored here because the book model's views are
// the only place it lives). Everything else is returned unchanged.
func normalizeID(raw string) string {
	if raw == "-" || strings.HasPrefix(raw, "#") {
		return ""
	}
	return raw
}

// Nodes returns the chapter's layout nodes in document order.
func Nodes(c book.Chapter) []Node {
	nodes, _, _ := extract(c)
	return nodes
}

// decorative is one images/ entry (or an image-bearing quest entry): L8's
// subject. Never a node.
type decorative struct {
	id    string
	image string
	x, y  float64
	hasXY bool
}

// extract mirrors the oracle's _quests + _images split over one chapter.
func extract(c book.Chapter) (nodes []Node, images []decorative, hideLines bool) {
	if v, ok := c.Doc().Get("default_hide_dependency_lines"); ok {
		if s, isScalar := v.(*snbt.Scalar); isScalar {
			if b, err := s.Bool(); err == nil && b {
				hideLines = true
			}
		}
	}

	// Decoratives and quests in true document order: walk the chapter's
	// top-level fields; the two list fields we understand are scanned in
	// order (images usually first — field order is alphabetical in real
	// books).
	for _, f := range c.Doc().Fields {
		list, isList := f.Value.(*snbt.List)
		if !isList || (f.Key != "images" && f.Key != "quests") {
			continue
		}
		for i := range list.Items {
			comp, isComp := list.Items[i].Value.(*snbt.Compound)
			if !isComp {
				continue
			}
			if _, hasImage := comp.Get("image"); hasImage {
				d := decorative{id: "?", image: "?"}
				if s, ok := scalarStringField(comp, "id"); ok {
					d.id = s
				}
				if s, ok := scalarStringField(comp, "image"); ok {
					d.image = s
				}
				if _, hasX := comp.Get("x"); hasX {
					d.x = scalarFloat(comp, "x")
					d.y = scalarFloat(comp, "y")
					_, hasY := comp.Get("y")
					d.hasXY = hasY
				}
				images = append(images, d)
				continue
			}
			if f.Key != "quests" {
				continue // decorative-less images entry: never a node
			}
			if n, ok := nodeFromDoc(comp); ok {
				nodes = append(nodes, n)
			}
		}
	}
	return nodes, images, hideLines
}

// CheckBook runs the geometry gate (L1–L10, minus the deferred L6/L7) over a
// loaded book, in the oracle's order: chapters in filename order, per chapter
// L1, L2, L3, L8, L4, L5, then L9/L10.
func CheckBook(b *book.Book) []gates.Finding {
	if len(b.Chapters) == 0 {
		return []gates.Finding{{
			Severity: gates.Hard,
			Message:  fmt.Sprintf("no chapter files under %s", filepath.Join(b.Dir, "chapters")),
		}}
	}
	var out []gates.Finding
	for _, c := range b.Chapters {
		out = append(out, CheckChapter(c)...)
	}
	return out
}

// CheckDir loads a book directory and runs CheckBook on it.
func CheckDir(dir string) ([]gates.Finding, error) {
	b, err := book.Load(dir)
	if err != nil {
		return nil, fmt.Errorf("layout: %w", err)
	}
	return CheckBook(b), nil
}

// CheckChapter runs the geometry gate over one chapter with the oracle's
// default options (margin 20).
func CheckChapter(c book.Chapter) []gates.Finding {
	nodes, images, hideLines := extract(c)
	return checkNodes(c.Filename, nodes, images, hideLines)
}

// checkNodes is the per-chapter gate. images are the chapter's decorative
// entries (nil in tests that only exercise node geometry); hideLines skips
// L9/L10 exactly as the oracle does — nothing is drawn, so line geometry
// cannot mislead anyone.
func checkNodes(file string, nodes []Node, images []decorative, hideLines bool) []gates.Finding {
	var out []gates.Finding
	add := func(f gates.Finding) {
		if len(f.Subjects) > 0 {
			seen := map[string]bool{}
			var uniq []string
			for _, s := range f.Subjects {
				if !seen[s] {
					seen[s] = true
					uniq = append(uniq, s)
				}
			}
			sort.Strings(uniq)
			f.Subjects = uniq
		}
		out = append(out, f)
	}

	placed := placedIndices(nodes)

	// --- L1: overlap -----------------------------------------------------
	for _, pair := range rangePairs(placed) {
		a, b := nodes[pair[0]], nodes[pair[1]]
		dx, dy := abs(a.X-b.X), abs(a.Y-b.Y)
		if dx <= eps && dy <= eps {
			continue // reported as stacked, not overlap
		}
		// Real books space nodes exactly one grid cell apart, i.e.
		// max(dx, dy) / min(size) == 1.0 (PLAN §0 fact table). Only call it
		// an overlap well inside that, so touching neighbours never fire.
		limit := minF(a.size(), b.size()) * OverlapLimit
		if dx < limit-eps && dy < limit-eps {
			add(gates.Finding{Rule: L1, Severity: gates.Hard, File: file,
				Message:  fmt.Sprintf("nodes %s and %s overlap (dx=%s, dy=%s)", a.ID, b.ID, g(dx), g(dy)),
				Subjects: []string{a.ID, b.ID}})
		}
	}

	// --- L2: stacked ------------------------------------------------------
	for _, pair := range rangePairs(placed) {
		a, b := nodes[pair[0]], nodes[pair[1]]
		if abs(a.X-b.X) <= eps && abs(a.Y-b.Y) <= eps {
			add(gates.Finding{Rule: L2, Severity: gates.Hard, File: file,
				Message:  fmt.Sprintf("nodes %s and %s share the same x/y", a.ID, b.ID),
				Subjects: []string{a.ID, b.ID}})
		}
	}

	// --- L3: out of bounds ------------------------------------------------
	for _, i := range placed {
		rest := make([]int, 0, len(placed)-1)
		for _, j := range placed {
			if j != i {
				rest = append(rest, j)
			}
		}
		bbox, ok := bboxOf(nodes, rest)
		if !ok {
			continue
		}
		n := nodes[i]
		gapX := maxF(bbox[0]-(n.X+n.size()/2), (n.X-n.size()/2)-bbox[2], 0)
		gapY := maxF(bbox[1]-(n.Y+n.size()/2), (n.Y-n.size()/2)-bbox[3], 0)
		if gapX > DefaultMargin || gapY > DefaultMargin {
			add(gates.Finding{Rule: L3, Severity: gates.Hard, File: file,
				Message: fmt.Sprintf("node %s is more than %s unit(s) outside the chapter content bbox",
					n.ID, g(DefaultMargin)),
				Subjects: []string{n.ID}})
		}
	}

	// --- L8: decorative image adrift (WARN: cosmetic) ----------------------
	if bbox, ok := bboxOf(nodes, placed); ok {
		for _, img := range images {
			if !img.hasXY {
				continue
			}
			gapX := maxF(bbox[0]-img.x, img.x-bbox[2], 0)
			gapY := maxF(bbox[1]-img.y, img.y-bbox[3], 0)
			if gapX > DefaultMargin || gapY > DefaultMargin {
				add(gates.Finding{Rule: L8, Severity: gates.Warn, File: file,
					Message: fmt.Sprintf("decorative image %s sits %s unit(s) outside the chapter content bbox",
						pyRepr(img.image), g(maxF(gapX, gapY, 0))),
					Subjects: []string{img.image}})
			}
		}
	}

	// --- L4: no dependency edge in or out (orphan) (WARN) ------------------
	ids := nodeIDs(nodes)
	incoming := map[string]bool{}
	outgoing := map[string]bool{}
	for _, n := range nodes {
		for _, d := range n.Deps {
			if _, inChapter := ids[d]; inChapter {
				outgoing[n.ID] = true
				incoming[d] = true
			}
		}
	}
	for _, n := range nodes {
		if !incoming[n.ID] && !outgoing[n.ID] {
			add(gates.Finding{Rule: L4, Severity: gates.Warn, File: file,
				Message:  fmt.Sprintf("node %s has no dependency edge in or out (orphan)", n.ID),
				Subjects: []string{n.ID}})
		}
	}

	// --- L5: long edge (WARN) ---------------------------------------------
	lengths := edgeLengths(nodes)
	if len(lengths) > 0 {
		values := make([]float64, len(lengths))
		for i, e := range lengths {
			values[i] = e.length
		}
		sort.Float64s(values)
		median := values[len(values)/2]
		if median > 0 {
			for _, e := range lengths {
				if e.length > longEdgeFactor*median {
					add(gates.Finding{Rule: L5, Severity: gates.Warn, File: file,
						Message: fmt.Sprintf("dependency %s -> %s spans %s units (median %s, limit 3x)",
							e.quest, e.dep, g(e.length), g(median)),
						Subjects: []string{e.quest, e.dep}})
				}
			}
		}
	}

	// --- L9/L10 (ported from FUQ validate.py): only when the chapter draws
	// its dependency lines — when they are hidden, geometry misleads nobody.
	if !hideLines {
		for _, lf := range lineFindings(nodes) {
			if lf.code == L10 {
				add(gates.Finding{Rule: L10, Severity: gates.Warn, File: file,
					Message:  fmt.Sprintf("dependency %s -> %s is already implied by another dependency — the edge draws a line that means nothing", lf.dep, lf.quest),
					Subjects: []string{lf.quest, lf.dep}})
			} else {
				add(gates.Finding{Rule: L9, Severity: gates.Warn, File: file,
					Message:  fmt.Sprintf("dependency %s -> %s passes under an unrelated quest — move one of them", lf.dep, lf.quest),
					Subjects: []string{lf.quest, lf.dep}})
			}
		}
	}

	return out
}

// placedIndices returns the indices of nodes with coordinates, in order.
func placedIndices(nodes []Node) []int {
	out := make([]int, 0, len(nodes))
	for i := range nodes {
		if nodes[i].HasXY {
			out = append(out, i)
		}
	}
	return out
}

// rangePairs lists i<j index pairs over the given indices, in order.
func rangePairs(idx []int) [][2]int {
	var out [][2]int
	for a := 0; a < len(idx); a++ {
		for b := a + 1; b < len(idx); b++ {
			out = append(out, [2]int{idx[a], idx[b]})
		}
	}
	return out
}

// bboxOf is the oracle's _bbox: (minx, miny, maxx, maxy) of the indexed
// nodes' boxes, false when there are none.
func bboxOf(nodes []Node, idx []int) (bbox [4]float64, ok bool) {
	first := true
	for _, i := range idx {
		n := nodes[i]
		x0, y0 := n.X-n.size()/2, n.Y-n.size()/2
		x1, y1 := n.X+n.size()/2, n.Y+n.size()/2
		if first {
			bbox = [4]float64{x0, y0, x1, y1}
			first = false
			continue
		}
		bbox[0] = minF(bbox[0], x0)
		bbox[1] = minF(bbox[1], y0)
		bbox[2] = maxF(bbox[2], x1)
		bbox[3] = maxF(bbox[3], y1)
	}
	return bbox, !first
}

func nodeIDs(nodes []Node) map[string]bool {
	out := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		out[n.ID] = true
	}
	return out
}

type edge struct {
	quest, dep string
	length     float64
}

// edgeLengths is the oracle's _edge_lengths: in-chapter dependency spans.
// Dependencies pointing outside the chapter (or at nodes without
// coordinates) are skipped, as the oracle skips them.
func edgeLengths(nodes []Node) []edge {
	pos := map[string]int{}
	for i, n := range nodes {
		if n.HasXY {
			pos[n.ID] = i
		}
	}
	var out []edge
	for _, n := range nodes {
		for _, d := range n.Deps {
			j, ok := pos[d]
			if !ok || !nodes[j].HasXY {
				continue // external dependency, pruned at merge
			}
			dx, dy := n.X-nodes[j].X, n.Y-nodes[j].Y
			out = append(out, edge{quest: n.ID, dep: d, length: math.Sqrt(dx*dx + dy*dy)})
		}
	}
	return out
}

type lineFinding struct {
	code       gates.Rule // L9 or L10
	quest, dep string
}

// lineFindings is the oracle's _line_findings: (L10, dep, quest) for every
// redundant edge, else (L9, dep, quest) for every edge that runs under an
// unrelated quest — one witness per edge, document order throughout.
func lineFindings(nodes []Node) []lineFinding {
	var out []lineFinding
	depsOf := map[string][]string{}
	placed := map[string]bool{}
	for _, n := range nodes {
		depsOf[n.ID] = n.Deps
		if n.HasXY {
			placed[n.ID] = true
		}
	}
	for _, n := range nodes {
		if !n.HasXY {
			continue
		}
		var local []string
		for _, d := range n.Deps {
			if placed[d] {
				local = append(local, d)
			}
		}
		for _, dep := range local {
			if impliedBySiblings(local, dep, depsOf) {
				out = append(out, lineFinding{code: L10, quest: n.ID, dep: dep})
				continue // a redundant edge is the finding; crossing moot
			}
			for _, other := range nodes {
				if !other.HasXY || other.ID == n.ID || other.ID == dep {
					continue
				}
				sx, sy := depXY(nodes, dep)
				if passesUnder([2]float64{sx, sy}, n.X, n.Y, other.X, other.Y) {
					out = append(out, lineFinding{code: L9, quest: n.ID, dep: dep})
					break // one witness per edge is enough
				}
			}
		}
	}
	return out
}

func depXY(nodes []Node, id string) (x, y float64) {
	for _, n := range nodes {
		if n.ID == id {
			return n.X, n.Y
		}
	}
	return 0, 0
}

// passesUnder is the oracle's _passes_under: does the segment start→end run
// under a quest sitting at (px, py)?
func passesUnder(start [2]float64, ex, ey, px, py float64) bool {
	dx, dy := ex-start[0], ey-start[1]
	lengthSq := dx*dx + dy*dy
	if lengthSq == 0 {
		return false
	}
	along := ((px-start[0])*dx + (py-start[1])*dy) / lengthSq
	if !(lineInterior0 < along && along < lineInterior1) {
		return false
	}
	return abs(start[0]+along*dx-px) < iconClearance &&
		abs(start[1]+along*dy-py) < iconClearance
}

// impliedBySiblings is the oracle's _implied_by_siblings: is target already
// reachable through one of the quest's other deps? If so, FTB still draws
// the edge — a line across the chapter that tells the player nothing.
func impliedBySiblings(questDeps []string, target string, depsOf map[string][]string) bool {
	seen := map[string]bool{}
	var stack []string
	for _, d := range questDeps {
		if d != target {
			stack = append(stack, d)
		}
	}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if node == target {
			return true
		}
		if seen[node] {
			continue
		}
		seen[node] = true
		stack = append(stack, depsOf[node]...)
	}
	return false
}

func scalarFloat(doc *snbt.Compound, key string) float64 {
	v, ok := doc.Get(key)
	if !ok {
		return 0
	}
	s, isScalar := v.(*snbt.Scalar)
	if !isScalar {
		return 0
	}
	f, err := s.Float64()
	if err != nil {
		return 0
	}
	return f
}

func scalarStringField(doc *snbt.Compound, key string) (string, bool) {
	v, ok := doc.Get(key)
	if !ok {
		return "", false
	}
	s, isScalar := v.(*snbt.Scalar)
	if !isScalar || s.Kind != snbt.KindString {
		return "", false
	}
	return s.Text(), true
}

// g renders a number the way the oracle's %g does (Python: 6 significant
// digits, trailing zeros stripped) so finding text matches it exactly.
func g(v float64) string {
	return strconv.FormatFloat(v, 'g', 6, 64)
}

// pyRepr renders a string the way Python's !r does for the plain path values
// real books carry: single quotes, unless the string itself contains one.
func pyRepr(s string) string {
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		return strconv.Quote(s)
	}
	return "'" + strings.ReplaceAll(s, `\`, `\\`) + "'"
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxF(vals ...float64) float64 {
	m := vals[0]
	for _, v := range vals[1:] {
		if v > m {
			m = v
		}
	}
	return m
}
