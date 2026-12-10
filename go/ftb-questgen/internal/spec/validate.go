package spec

// Validation: the structural and cross-reference rules decode cannot check.
// Pure function of the decoded spec — no I/O, no clock, no map-order output
// (findings come back in document order), so running it twice gives the same
// list (the acceptance's "validation is idempotent").
//
// What Validate owns (and what build relies on before it touches disk):
//
//   - ids the spec does carry: module in the reserved block, chapter slots
//     unique and 1–255, filenames/name patterns, case-insensitive uniqueness
//     of chapter and table filenames (fsutil's rule, checked here too so a
//     spec can be rejected before anything is written)
//   - the quest graph: quest ids unique across the spec (they name
//     dependencies and TODO:<key> prose keys unambiguously), dependencies
//     resolve to a quest of the spec (cross-chapter dependencies are
//     allowed — build emits a whole book, so they resolve like any other
//     donor-internal edge; the FUQ MODULE-SPEC's same-chapter-only rule is
//     a one-droppable-file packaging rule we do not inherit), no self-deps,
//     no cycles — an acyclic graph is also a hard lint finding (R6) on the
//     built book, but failing at the spec is the cheaper review loop
//   - table interlock (PLAN.md §8): every table-backed reward's `table` name
//     resolves in the module-wide namespace; an unresolvable name is a HARD
//     error naming the ref — AAG's warn-and-skip (which silently drops
//     rewards) is deliberately not reproduced (see testdata fixtures)
//   - table shape: ≥1 entry, no table-backed entries (nested table refs are
//     meaningless), positive weights, loot_size/empty_weight ≥ 0
//   - blank titles rejected early (R3's hard rule fires on the built book's
//     lang file; the spec is the cheaper place to catch it)
//
// Not here (documented, deliberate): item ids are syntax-checked only —
// "does the pack actually have this item" needs the pack scan / item
// manifest, which is M7's `spec check` (unknown ids are WARN there, §1.7).

import (
	"fmt"
	"strings"
)

// validateFTB is the original validator: the FTB path stays byte-identical.
// Validate dispatches on the spec's target (see validate_questlog.go).
func validateFTB(sp *Spec) []error {
	es := errors{}

	if sp.ModuleSet && (sp.Module < 0x70 || sp.Module > 0x7F) {
		// decode already rejected this; the check keeps Validate sound for
		// specs built programmatically.
		es = append(es, fmt.Errorf("module: %d is outside the reserved block for generated content (0x70–0x7F)", sp.Module))
	}

	// The module-wide table namespace: spec-level tables first, then
	// chapter-level blocks, then quest-level blocks, in document order —
	// the same order build assigns table numbers in.
	ns := &tableNamespace{byName: map[string]*Table{}}

	// filename/name uniqueness (case-insensitive — they become filenames).
	chapterStems := map[string]bool{}
	tableStems := map[string]bool{}

	if len(sp.Chapters) == 0 {
		es = append(es, fmt.Errorf("chapters: a spec needs at least one chapter"))
	}
	for i, t := range sp.Tables {
		if err := validateTableName(t, fmt.Sprintf("tables[%d]", i), tableStems); err != nil {
			es = append(es, err)
		}
		ns.add(t)
	}

	explicit := map[int]bool{}
	for i, c := range sp.Chapters {
		path := fmt.Sprintf("chapters[%d]", i)
		if !filenameRe.MatchString(c.Filename) {
			es = append(es, fmt.Errorf("%s: filename %q must match [a-z0-9][a-z0-9_-]*", path, c.Filename))
		}
		if chapterStems[strings.ToLower(c.Filename)] {
			es = append(es, fmt.Errorf("%s: filename %q is used twice (filenames must be unique case-insensitively)", path, c.Filename))
		}
		chapterStems[strings.ToLower(c.Filename)] = true
		if c.NumberSet {
			if c.Number < 1 || c.Number > 0xFF {
				es = append(es, fmt.Errorf("%s: number %d must be 1–255", path, c.Number))
			} else if explicit[c.Number] {
				es = append(es, fmt.Errorf("%s: number %d is used by two chapters", path, c.Number))
			}
			explicit[c.Number] = true
		}
		if strings.TrimSpace(c.Title) == "" && c.Title != "" {
			es = append(es, fmt.Errorf("%s: title is blank", path))
		}
		if c.Icon != "" && !validItemID(c.Icon) {
			es = append(es, itemIDError(path+".icon", c.Icon))
		}
		for j, t := range c.Tables {
			tp := fmt.Sprintf("%s.tables[%d]", path, j)
			if err := validateTableName(t, tp, tableStems); err != nil {
				es = append(es, err)
			}
			ns.add(t)
		}
		// Quest-level blocks register before any quest validates, so a
		// quest may reference its own block and any earlier one.
		for j, q := range c.Quests {
			for k, t := range q.Tables {
				tp := fmt.Sprintf("%s.quests[%d].tables[%d]", path, j, k)
				if err := validateTableName(t, tp, tableStems); err != nil {
					es = append(es, err)
				}
				ns.add(t)
			}
		}
		for j, q := range c.Quests {
			es = append(es, validateQuest(path, j, q, ns)...)
		}
	}

	// Duplicate chapter slot numbers when both explicit and implicit
	// numbering mix: implicit numbers fill the free slots in order.
	assigned, err := assignChapterNumbers(sp)
	if err != nil {
		es = append(es, err)
	} else {
		for i, c := range sp.Chapters {
			c.Number, c.NumberSet = assigned[i], true
		}
	}

	// Table namespace duplicates and entry validation happen here, after
	// every block is registered (chapter A's quest may use chapter B's
	// block name).
	for i, t := range sp.Tables {
		es = append(es, validateTableEntries(t, fmt.Sprintf("tables[%d]", i), ns)...)
	}
	for ci, c := range sp.Chapters {
		for ti, t := range c.Tables {
			es = append(es, validateTableEntries(t, fmt.Sprintf("chapters[%d].tables[%d]", ci, ti), ns)...)
		}
		for qi, q := range c.Quests {
			for ti, t := range q.Tables {
				es = append(es, validateTableEntries(t, fmt.Sprintf("chapters[%d].quests[%d].tables[%d]", ci, qi, ti), ns)...)
			}
		}
	}

	// Table names must be unique across the whole namespace — byName keeps
	// the first, so a second add with the same name silently shadows.
	seen := map[string]bool{}
	for _, t := range ns.names {
		lower := strings.ToLower(t)
		if seen[lower] {
			es = append(es, fmt.Errorf("table name %q is used by two tables (names must be unique case-insensitively)", t))
		}
		seen[lower] = true
	}

	// The quest graph, spec-wide.
	es = append(es, resolveGraph(sp)...)

	// Findings stay in append order — it is already deterministic
	// (document order), and sorting cannot improve on that.
	return es
}

// assignChapterNumbers fills the chapter slot each chapter gets: explicit
// numbers keep theirs, the rest take the free slots in document order. An
// impossible assignment (more chapters than slots, or explicit numbers
// already rejected above) errors here for the implicit path.
func assignChapterNumbers(sp *Spec) ([]int, error) {
	assigned := make([]int, len(sp.Chapters))
	taken := map[int]bool{}
	for i, c := range sp.Chapters {
		if c.NumberSet && c.Number >= 1 && c.Number <= 0xFF {
			assigned[i] = c.Number
			taken[c.Number] = true
		}
	}
	nxt := 1
	for i := range assigned {
		if assigned[i] != 0 {
			continue
		}
		for taken[nxt] {
			nxt++
		}
		if nxt > 0xFF {
			return nil, fmt.Errorf("chapters: more than 255 chapters cannot be numbered")
		}
		assigned[i] = nxt
		taken[nxt] = true
	}
	return assigned, nil
}

func validateTableName(t *Table, path string, stems map[string]bool) error {
	if !nameRe.MatchString(t.Name) {
		return fmt.Errorf("%s: table name %q must match [a-z0-9][a-z0-9_.-]*", path, t.Name)
	}
	stem := t.Filename
	if stem == "" {
		stem = t.Name
	}
	if !filenameRe.MatchString(stem) {
		return fmt.Errorf("%s: table filename %q must match [a-z0-9][a-z0-9_-]*", path, stem)
	}
	if stems[strings.ToLower(stem)] {
		return fmt.Errorf("%s: table filename %q is used twice (filenames must be unique case-insensitively)", path, stem)
	}
	stems[strings.ToLower(stem)] = true
	if strings.TrimSpace(t.Title) == "" && t.Title != "" {
		return fmt.Errorf("%s: title is blank", path)
	}
	if t.Icon != "" && !validItemID(t.Icon) {
		return itemIDError(path+".icon", t.Icon)
	}
	if t.LootSize < 0 {
		return fmt.Errorf("%s: loot_size %d is negative", path, t.LootSize)
	}
	if t.EmptyWeight < 0 {
		return fmt.Errorf("%s: empty_weight %d is negative", path, t.EmptyWeight)
	}
	return nil
}

func validateQuest(chapterPath string, i int, q *Quest, ns *tableNamespace) []error {
	path := fmt.Sprintf("%s.quests[%d]", chapterPath, i)
	var es []error

	if !nameRe.MatchString(q.ID) {
		es = append(es, fmt.Errorf("%s: quest id %q must match [a-z0-9][a-z0-9_.-]*", path, q.ID))
	}
	if strings.TrimSpace(q.Title) == "" && q.Title != "" {
		es = append(es, fmt.Errorf("%s: title is blank", path))
	}
	if strings.TrimSpace(q.Subtitle) == "" && q.Subtitle != "" {
		es = append(es, fmt.Errorf("%s: subtitle is blank", path))
	}
	if q.Icon != "" && !validItemID(q.Icon) {
		es = append(es, itemIDError(path+".icon", q.Icon))
	}
	if q.SizeSet && q.Size <= 0 {
		es = append(es, fmt.Errorf("%s: size %g must be positive", path, q.Size))
	}

	if len(q.Tasks) == 0 {
		es = append(es, fmt.Errorf("%s: a quest needs at least one task", path))
	}

	// table refs resolve against the module-wide namespace — a hard error
	// naming the ref (PLAN.md §8 interlock; the warn-and-skip is not
	// reproduced).
	for j, o := range q.Rewards {
		rpath := fmt.Sprintf("%s.rewards[%d]", path, j)
		if !o.tableRef() {
			continue
		}
		name := o.StringValue("table")
		if _, ok := ns.lookup(name); !ok {
			es = append(es, fmt.Errorf("%s: table %q has no matching tables: block (authored tables are the namespace; an unresolvable ref is a hard error)", rpath, name))
		}
	}

	// weight is a table-entry field only.
	for j, o := range q.Rewards {
		if o.Has("weight") {
			es = append(es, fmt.Errorf("%s.rewards[%d]: field \"weight\" belongs to table entries, not quest rewards", path, j))
		}
	}

	// dependencies resolve spec-wide (cross-chapter deps are allowed —
	// build emits a whole book, so they resolve like any other
	// donor-internal edge); resolution itself happens in resolveGraph, the
	// cycle check lives there too. Only self-deps are flagged here.
	for _, d := range q.Dependencies {
		if d == q.ID {
			es = append(es, fmt.Errorf("%s: quest depends on itself", path))
		}
	}
	return es
}

// resolveGraph checks the spec-wide quest graph: quest ids unique across
// the spec (they name dependencies and TODO:<key> prose keys), every
// dependency naming a quest of the spec (cross-chapter dependencies are
// allowed — build emits a whole book, so they resolve like any other
// donor-internal edge; the FUQ MODULE-SPEC's same-chapter-only rule is a
// one-droppable-file packaging rule the spec does not inherit), and the
// graph acyclic (the same rule gates R6 enforces on the built book).
func resolveGraph(sp *Spec) []error {
	var es []error

	known := map[string]bool{}
	located := map[string]string{}
	for ci, c := range sp.Chapters {
		for qi, q := range c.Quests {
			if first, dup := located[q.ID]; dup {
				es = append(es, fmt.Errorf("chapters[%d].quests[%d]: quest id %q is used again (already %s — quest ids must be unique across the spec)", ci, qi, q.ID, first))
			}
			located[q.ID] = fmt.Sprintf("chapters[%d].quests[%d]", ci, qi)
			known[q.ID] = true
		}
	}

	for ci, c := range sp.Chapters {
		for qi, q := range c.Quests {
			path := fmt.Sprintf("chapters[%d].quests[%d]", ci, qi)
			seenInQuest := map[string]bool{}
			for _, d := range q.Dependencies {
				if _, ok := known[d]; !ok {
					es = append(es, fmt.Errorf("%s: dependency %q is not a quest of the spec", path, d))
					continue
				}
				if seenInQuest[d] {
					es = append(es, fmt.Errorf("%s: dependency %q is listed twice", path, d))
				}
				seenInQuest[d] = true
			}
		}
	}

	// Cycle check (same rule as gates R6 on the built book): depth-first
	// with three states; deterministic order.
	state := map[string]int{} // 1 = in progress, 2 = done
	var stack []string
	var visit func(q *Quest)
	visit = func(q *Quest) {
		state[q.ID] = 1
		stack = append(stack, q.ID)
		for _, d := range q.Dependencies {
			if _, ok := known[d]; !ok {
				continue
			}
			switch state[d] {
			case 1:
				start := 0
				for i, n := range stack {
					if n == d {
						start = i
						break
					}
				}
				path := append(append([]string{}, stack[start:]...), d)
				es = append(es, fmt.Errorf("dependency cycle: %s", strings.Join(path, " -> ")))
			case 0:
				for _, c := range sp.Chapters {
					for _, other := range c.Quests {
						if other.ID == d {
							visit(other)
							break
						}
					}
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[q.ID] = 2
	}
	for _, c := range sp.Chapters {
		for _, q := range c.Quests {
			if state[q.ID] == 0 {
				visit(q)
			}
		}
	}
	return es
}

// validateTableEntries checks one authored table's entries: at least one
// entry, no table-backed entry types (a nested table ref is meaningless),
// positive weights, and no pass-through fields where they mean nothing.
func validateTableEntries(t *Table, path string, ns *tableNamespace) []error {
	var es []error
	if len(t.Rewards) == 0 {
		es = append(es, fmt.Errorf("%s: table %q needs at least one entry", path, t.Name))
	}
	for i, o := range t.Rewards {
		epath := fmt.Sprintf("%s.rewards[%d]", path, i)
		if o.tableRef() {
			es = append(es, fmt.Errorf("%s: table entries cannot be table-backed (type %q would reference another table)", epath, o.Type))
		}
		if f, ok := o.Field("weight"); ok {
			w, isFloat := f.Value.(Float)
			if !isFloat || w <= 0 {
				es = append(es, fmt.Errorf("%s: weight must be a positive number", epath))
			}
		}
		for _, pass := range []string{"auto", "team_reward"} {
			if o.Has(pass) {
				es = append(es, fmt.Errorf("%s: field %q has no meaning on a table entry", epath, pass))
			}
		}
	}
	return es
}
