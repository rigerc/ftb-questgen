package gates

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/ids"
	"ftb-questgen/internal/snbt"
)

// LintBook runs rules R1–R20 over a loaded book with default options (see
// LintBookWith). The findings come back in a deterministic order (fixture
// order, then rule sections in the Python oracle's order) — the Python
// script iterates hash sets, so its finding order varies per run; parity
// is asserted on the finding sets, not the order.
func LintBook(b *book.Book) []Finding { return LintBookWith(b, LintOptions{}) }

// LintDir loads a book directory and lints it with default options.
func LintDir(dir string) ([]Finding, error) { return LintDirWith(dir, LintOptions{}) }

// depEdge is one dependency reference, for R2 (resolution) and R6 (cycles).
type depEdge struct {
	quest string // dependent quest id ("" when the object carries no id)
	dep   string // dependency id as written
	file  string // chapter filename, for the finding label
}

type lintState struct {
	book *book.Book
	opts LintOptions

	findings []Finding

	// chapter id -> owning chapter filename. Python's chapter_ids: every
	// looks-like-an-id chapter value, valid or not.
	chapterIDs map[string]string
	// object id -> owning chapter filename; non-task, non-image objects
	// (chapter ids, quests, quest_links, unknowns). Python's `ids` dict.
	objIDs map[string]string
	// quest-level dependency edges, for R2 and R6.
	edges []depEdge
	// group ids from chapter_groups.snbt (valid 16-hex only, as the
	// Python GROUP_IDS regex collects).
	groups     map[string]bool
	groupsDone bool
}

func (st *lintState) add(f Finding) {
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
	st.findings = append(st.findings, f)
}

func (st *lintState) lint() {
	b := st.book
	if len(b.Chapters) == 0 {
		st.add(Finding{
			Severity: Hard,
			Message:  fmt.Sprintf("no chapter files under %s", filepath.Join(b.Dir, "chapters")),
		})
		return
	}

	st.chapterIDs = map[string]string{}
	st.objIDs = map[string]string{}

	// --- per-chapter pass: R4, R1, dependency edges ----------------------
	for _, c := range b.Chapters {
		st.lintChapter(c)
	}

	// --- R2: dependencies resolve ---------------------------------------
	known := map[string]bool{}
	for id := range st.objIDs {
		known[id] = true
	}
	for id := range st.chapterIDs {
		known[id] = true
	}
	for _, e := range st.edges {
		if !known[e.dep] {
			st.add(Finding{
				Rule:     R2,
				Severity: Hard,
				File:     e.file,
				Message:  fmt.Sprintf("dependency %s target not found in book", e.dep),
				Subjects: []string{e.dep},
			})
		}
	}

	// --- R3: lang titles exist (warn) / non-blank (hard) ----------------
	st.lintLangTitles()

	// --- R5: unprefixed task/reward types -------------------------------
	for _, c := range b.Chapters {
		st.lintNamespacedTypes(c.Filename, c.Doc())
	}
	if doc := b.DataDoc(); doc != nil {
		st.lintNamespacedTypes("data.snbt", doc)
	}

	// --- R6: dependency cycles ------------------------------------------
	st.lintCycles(known)

	// --- R7: comma-separated field lines (lexical) ----------------------
	for _, c := range b.Chapters {
		st.lintCommaLines(c)
	}

	// --- R8: reward table references resolve ----------------------------
	st.lintTableRefs()

	// --- R9: id-templating residue (lexical) ----------------------------
	for _, c := range b.Chapters {
		st.lintResidue(c.Filename, c.Bytes())
	}
	for _, lf := range b.Lang {
		st.lintResidue("lang/"+lf.Locale+".snbt", lf.Bytes())
	}

	// --- R10: lang keys point at existing objects (warn) ----------------
	st.lintLangKeys()

	// --- R11: chapter groups exist --------------------------------------
	for _, c := range b.Chapters {
		st.lintChapterGroup(c)
	}

	// --- R13: every id is < 2^63 (lexical) ------------------------------
	for _, c := range b.Chapters {
		st.lintUnloadable(c.Filename, c.Bytes())
	}
	for _, lf := range b.Lang {
		st.lintUnloadable("lang/"+lf.Locale+".snbt", lf.Bytes())
	}
	// Reward-table files carry object ids too (PLAN.md §6.13: a table id
	// obeys the same [2, 2^63) rule — FTB regenerates a bad table id exactly
	// like a quest id, taking every table_id ref with it). The Python oracle
	// does NOT scan reward_tables here (its `texts` map is chapters + lang
	// only), so this loop is a documented improvement over the oracle, not
	// parity: a high-bit table id would otherwise load "successfully", orphan
	// every referencing quest's table_id, and report a happy book.
	for _, t := range b.Tables {
		st.lintUnloadable("reward_tables/"+t.Filename, t.Bytes())
	}

	// --- M6 (R14–R20) ----------------------------------------------------
	// Oracle section order: R14, R15, R16, R17, R18, R19, R20.
	st.lintKnownTypes()  // R14: known types with their required fields
	st.lintDataSchema()  // R15: data.snbt is well-formed
	st.lintKubeJS()      // R16: custom rewards ↔ KubeJS handlers (warn)
	st.lintColorCodes()  // R17: valid color codes in lang (warn)
	st.lintGroupTitles() // R18: chapter groups have titles
	st.lintCrateNames()  // R19: crate-named tables carry a rarity word (warn)
	st.lintSilentTasks() // R20: silent task types (stage hard, location warn)
}

// lintChapter is the per-chapter pass: snbt_lint.py's collect_ids plus its
// R4 checks.
func (st *lintState) lintChapter(c book.Chapter) {
	name := c.Filename
	stem := strings.TrimSuffix(name, ".snbt")

	// R4: the chapter's own id — the root object's id. Python picks the
	// first looks-like-an-id `id:` line in the file, which is the chapter's
	// own unless the chapter root has none (then Python falls through to a
	// quest id; here the structural answer is "cannot determine", which only
	// differs on already-broken books).
	rootID, hasID := quotedField(c.Doc(), "id")
	if !hasID || !looksLikeObjectID(rootID) {
		st.add(Finding{Rule: R4, Severity: Hard, File: name,
			Message: "could not determine chapter object id"})
	} else {
		st.chapterIDs[rootID] = name
		if !validID(rootID) {
			st.add(Finding{Rule: R4, Severity: Hard, File: name,
				Message:  fmt.Sprintf("chapter id %q is not 16 uppercase hex", rootID),
				Subjects: []string{rootID}})
		}
	}

	// R4: the filename field matches the file.
	fn, hasFN := quotedField(c.Doc(), "filename")
	switch {
	case !hasFN:
		st.add(Finding{Rule: R4, Severity: Hard, File: name,
			Message: "missing required `filename` field"})
	case fn != stem:
		st.add(Finding{Rule: R4, Severity: Hard, File: name,
			Message: fmt.Sprintf("filename %q != %q", fn, stem)})
	}

	// Collect every id-bearing object (R1) and every dependency reference
	// (R1/R2/R6). Python's regexes are file-global, so both scans cover the
	// whole document; the images subtree is the one exclusion (see walk).
	walk(c.Doc(), false, func(comp *snbt.Compound, inImages bool) {
		st.collectDeps(comp, name)
		id, ok := quotedField(comp, "id")
		if !ok || inImages || !looksLikeObjectID(id) {
			return // namespaced item ids are never object ids
		}
		if comp != c.Doc() {
			if _, isTask := quotedField(comp, "type"); isTask {
				if !validID(id) {
					st.add(Finding{Rule: R1, Severity: Hard, File: name,
						Message:  fmt.Sprintf("invalid task/reward id %q", id),
						Subjects: []string{id}})
				}
				return
			}
		}
		st.objIDs[id] = name
		if !validID(id) {
			st.add(Finding{Rule: R1, Severity: Hard, File: name,
				Message:  fmt.Sprintf("invalid object id %q", id),
				Subjects: []string{id}})
		}
	})
}

// collectDeps mirrors the DEPS_FIELD/DEP_ITEM extraction: every quoted item
// of every `dependencies` list on one object. Invalid ids are flagged (R1)
// AND still become edges — Python resolves them against the known set too
// (R2), which is why a typo'd dependency gets two findings.
func (st *lintState) collectDeps(comp *snbt.Compound, file string) {
	v, ok := comp.Get("dependencies")
	if !ok {
		return
	}
	list, ok := v.(*snbt.List)
	if !ok {
		return
	}
	questID := ""
	if id, ok := quotedField(comp, "id"); ok && looksLikeObjectID(id) {
		questID = id
	}
	for i := range list.Items {
		s, ok := list.Items[i].Value.(*snbt.Scalar)
		if !ok || s.Kind != snbt.KindString {
			continue
		}
		dep := s.Text()
		if !validID(dep) {
			st.add(Finding{Rule: R1, Severity: Hard, File: file,
				Message:  fmt.Sprintf("invalid dependency id %q", dep),
				Subjects: []string{dep}})
		}
		st.edges = append(st.edges, depEdge{quest: questID, dep: dep, file: file})
	}
}

// lintLangTitles mirrors the R3 section: missing chapter/quest titles are
// warnings; a title that is blank once color codes are stripped is hard —
// that is the shape the styled generator writes for a blank input.
func (st *lintState) lintLangTitles() {
	langKeys := st.langKeySet()

	// chapter titles, ids in sorted order for determinism (the Python
	// script iterates a set). The finding's File is the owning chapter; the
	// Python oracle prints "chapters/<id>.snbt" here.
	for _, cid := range sortedKeys(st.chapterIDs) {
		if !langKeys["chapter."+cid+".title"] {
			st.add(Finding{Rule: R3, Severity: Warn,
				File:     st.chapterIDs[cid],
				Message:  fmt.Sprintf("missing lang key chapter.%s.title", cid),
				Subjects: []string{cid}})
		}
	}
	// quest titles: every non-task object id that is not a chapter id.
	questIDs := map[string]bool{}
	for id := range st.objIDs {
		if _, isChapter := st.chapterIDs[id]; !isChapter {
			questIDs[id] = true
		}
	}
	for _, qid := range sortedKeys(questIDs) {
		if !langKeys["quest."+qid+".title"] {
			st.add(Finding{Rule: R3, Severity: Warn, File: "lang",
				Message:  fmt.Sprintf("missing quest.%s.title", qid),
				Subjects: []string{qid}})
		}
	}

	// blank titles: hard.
	for _, lf := range st.book.Lang {
		for _, e := range lf.Entries() {
			kind, id, ok := titleKey(e.Key)
			if !ok {
				continue
			}
			s, isStr := e.Value.(*snbt.Scalar)
			if !isStr || s.Kind != snbt.KindString {
				continue
			}
			if plain := strings.TrimSpace(stripColorCodes(s.Text())); plain == "" {
				st.add(Finding{Rule: R3, Severity: Hard, File: "lang",
					Message: fmt.Sprintf("%s.%s.title is blank once color codes are stripped (%q)",
						kind, id, s.Text()),
					Subjects: []string{id}})
			}
		}
	}
}

// titleKey splits "chapter.<id>.title" / "quest.<id>.title" /
// "chapter_group.<id>.title" into (kind, id), mirroring the Python
// TITLE_VALUE regex (which only knows these three kinds and the .title
// suffix; id hex is case-insensitive there).
func titleKey(key string) (kind, id string, ok bool) {
	for _, k := range []string{"chapter_group", "chapter", "quest"} {
		rest, found := strings.CutPrefix(key, k+".")
		if !found {
			continue
		}
		id, suffix, found := strings.Cut(rest, ".")
		if !found || suffix != "title" || len(id) != 16 || !isHexish(id) {
			return "", "", false
		}
		return k, id, true
	}
	return "", "", false
}

// langKeySet mirrors Python's LANG_KEY collection: every lang key whose
// value is a quoted string on the same line. List-valued keys (subtitles,
// quest_desc) are not in this set, exactly as the regex sees it.
func (st *lintState) langKeySet() map[string]bool {
	keys := map[string]bool{}
	for _, lf := range st.book.Lang {
		for _, e := range lf.Entries() {
			if s, ok := e.Value.(*snbt.Scalar); ok && s.Kind == snbt.KindString {
				keys[e.Key] = true
			}
		}
	}
	return keys
}

// lintNamespacedTypes mirrors R5: a quoted `type:` value containing ":" is a
// namespaced (item-style) type — never valid for tasks or rewards. Scanned
// over chapters and data.snbt, like the Python TYPE_FIELD pass.
func (st *lintState) lintNamespacedTypes(file string, doc *snbt.Compound) {
	walk(doc, false, func(comp *snbt.Compound, _ bool) {
		t, ok := quotedField(comp, "type")
		if !ok || !strings.Contains(t, ":") {
			return
		}
		st.add(Finding{Rule: R5, Severity: Hard, File: file,
			Message: fmt.Sprintf("namespaced task/reward type %q", t)})
	})
}

// lintCycles mirrors R6's intent ("dependency graph is acyclic") over the
// quest-level graph. The Python implementation builds a chapter-stem graph
// (graph[dep] = set of chapter stems), which cannot produce a cycle unless a
// chapter file is named as its own hex id — effectively dead code for real
// books; this engine resolves real quest-level cycles instead and reports
// them in the same "dependency cycle: a -> b -> a" shape. Edges through
// unknown dependency ids are skipped, as in the Python graph build.
func (st *lintState) lintCycles(known map[string]bool) {
	graph := map[string][]string{}
	inGraph := map[string]bool{}
	for _, e := range st.edges {
		if !known[e.dep] || e.quest == "" {
			continue
		}
		if !contains(graph[e.dep], e.quest) {
			graph[e.dep] = append(graph[e.dep], e.quest)
		}
		inGraph[e.dep] = true
	}

	state := map[string]int{} // 1 = in progress, 2 = done
	var stack []string
	var dfs func(node string)
	dfs = func(node string) {
		state[node] = 1
		stack = append(stack, node)
		for _, next := range sortedStrings(graph[node]) {
			switch state[next] {
			case 1:
				start := 0
				for i, n := range stack {
					if n == next {
						start = i
						break
					}
				}
				path := append(append([]string{}, stack[start:]...), next)
				st.add(Finding{Rule: R6, Severity: Hard,
					Message:  "dependency cycle: " + strings.Join(path, " -> "),
					Subjects: path})
			case 0:
				dfs(next)
			}
		}
		stack = stack[:len(stack)-1]
		state[node] = 2
	}
	for _, node := range sortedKeys(inGraph) {
		if state[node] == 0 {
			dfs(node)
		}
	}
}

// lintCommaLines mirrors R7 (COMMA_LINES) over the re-emitted chapter text:
// a line holding a bare field with a trailing comma — SNBT separates
// same-level fields with newlines. Lang files are not scanned, exactly as in
// the Python script (texts = chapters only).
func (st *lintState) lintCommaLines(c book.Chapter) {
	text := c.Bytes()
	off := 0
	for off < len(text) {
		end := off
		for end < len(text) && text[end] != '\n' {
			end++
		}
		if isCommaFieldLine(text[off:end]) {
			st.add(Finding{Rule: R7, Severity: Hard, File: c.Filename,
				Line:    lineAt(text, off),
				Message: "trailing comma on a field line"})
		}
		off = end + 1
	}
}

func isCommaFieldLine(line []byte) bool {
	s := strings.TrimLeft(string(line), " \t\r")
	if strings.ContainsAny(s, "{}[]") {
		return false
	}
	return strings.HasSuffix(strings.TrimRight(s, " \t\r"), ",")
}

// lintTableRefs mirrors R8: reward table references resolve in
// reward_tables/. The Python script keys its table map by the signed long
// the game stores (snbt_lint.table_long); the book model already parsed the
// tables. Chapters only — the Python script scans chapter texts.
func (st *lintState) lintTableRefs() {
	tables := map[int64]string{} // signed long -> table file stem
	stems := map[string]bool{}
	for _, t := range st.book.Tables {
		if id := t.RawID(); validID(id) {
			if v, err := tableLong(id); err == nil {
				tables[v] = strings.TrimSuffix(t.Filename, ".snbt")
			}
		}
		stems[strings.TrimSuffix(t.Filename, ".snbt")] = true
	}
	for _, c := range st.book.Chapters {
		walk(c.Doc(), false, func(comp *snbt.Compound, _ bool) {
			if raw, ok := rawField(comp, "table_id"); ok {
				if !isDecimalLong(raw) {
					st.add(Finding{Rule: R8, Severity: Hard, File: c.Filename,
						Message: fmt.Sprintf("malformed table_id %q — must be a decimal long", raw)})
				} else if value, err := parseDecimal(raw[:len(raw)-1]); err != nil {
					// A decimal too big for a long cannot match any table;
					// Python prints the digits as its bignum holds them.
					st.add(Finding{Rule: R8, Severity: Hard, File: c.Filename,
						Message: fmt.Sprintf("table_id %s has no matching reward_tables/ entry", raw[:len(raw)-1])})
				} else if _, ok := tables[value]; !ok {
					st.add(Finding{Rule: R8, Severity: Hard, File: c.Filename,
						Message: fmt.Sprintf("table_id %d has no matching reward_tables/ entry", value)})
				}
			}
			if ref, ok := quotedField(comp, "reward_table"); ok && !stems[ref] {
				st.add(Finding{Rule: R8, Severity: Hard, File: c.Filename,
					Message:  fmt.Sprintf("reward_table %q has no matching reward_tables/ entry", ref),
					Subjects: []string{ref}})
			}
		})
	}
}

// isDecimalLong mirrors the Python `\d+L` fullmatch on the raw token.
func isDecimalLong(raw string) bool {
	if len(raw) < 2 || raw[len(raw)-1] != 'L' {
		return false
	}
	for i := 0; i < len(raw)-1; i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return false
		}
	}
	return true
}

// parseDecimal parses a non-negative decimal long; the caller has already
// validated the digits.
func parseDecimal(s string) (int64, error) {
	var v int64
	for i := 0; i < len(s); i++ {
		d := int64(s[i] - '0')
		if v > (1<<63-1-d)/10 {
			return 0, fmt.Errorf("table_id %s overflows a long", s)
		}
		v = v*10 + d
	}
	return v, nil
}

// lintResidue mirrors R9: id-templating residue (`__R1__`) means a
// substitution never ran; it must never reach a book.
//
// The same rule carries the TODO-prose flag (PLAN.md §8 Prose: "the gates
// flag any TODO: token that reaches a book as templating residue (R9 — R20
// is taken by the silent-task-type rule)"): draft descriptions carry
// `TODO:<key>` placeholder tokens, and a draft that slips through merge
// unflagged would ship unwritten prose. WARN, not hard — a draft book is
// exactly where they are expected (the M4 build emits them deliberately);
// --strict (M6) promotes them.
func (st *lintState) lintResidue(file string, text []byte) {
	for _, loc := range residuePattern.FindAllIndex(text, -1) {
		st.add(Finding{Rule: R9, Severity: Hard, File: file,
			Line:    lineAt(text, loc[0]),
			Message: fmt.Sprintf("id-templating residue %s", text[loc[0]:loc[1]])})
	}
	for _, loc := range todoPattern.FindAllIndex(text, -1) {
		st.add(Finding{Rule: R9, Severity: Warn, File: file,
			Line:    lineAt(text, loc[0]),
			Message: fmt.Sprintf("TODO prose placeholder %s (rewrite before this reaches players)", text[loc[0]:loc[1]])})
	}
}

// langKeyPattern mirrors R10's LANG_ID_KEY: chapter/quest/chapter_group keys
// carrying a 16-hex id (either case).
var langKeyPattern = regexp.MustCompile(`^(chapter_group|chapter|quest)\.([0-9A-Fa-f]{16})\.`)

// lintLangKeys mirrors R10 (WARN): every such lang key must point at an
// object that exists in the book (objects, chapter ids, groups).
func (st *lintState) lintLangKeys() {
	known := map[string]bool{}
	for id := range st.objIDs {
		known[id] = true
	}
	for id := range st.chapterIDs {
		known[id] = true
	}
	st.collectGroups()
	for id := range st.groups {
		known[id] = true
	}
	for _, lf := range st.book.Lang {
		for _, e := range lf.Entries() {
			m := langKeyPattern.FindStringSubmatch(e.Key)
			if m == nil || known[m[2]] {
				continue
			}
			st.add(Finding{Rule: R10, Severity: Warn, File: "lang",
				Message:  fmt.Sprintf("%s.%s matches no object in the book", m[1], m[2]),
				Subjects: []string{m[2]}})
		}
	}
}

// lintChapterGroup mirrors R11: the chapter's `group:` id must exist in
// chapter_groups.snbt (or be FTB's all-zeros default group). A missing or
// non-16-hex group field is the default group (warn) — the Python GROUP_REF
// regex only matches 16 uppercase hex.
func (st *lintState) lintChapterGroup(c book.Chapter) {
	st.collectGroups()
	ref, ok := quotedField(c.Doc(), "group")
	switch {
	case !ok || !validID(ref):
		st.add(Finding{Rule: R11, Severity: Warn, File: c.Filename,
			Message: "no `group:` field (default group)"})
	case ref != "0000000000000000" && !st.groups[ref]:
		st.add(Finding{Rule: R11, Severity: Hard, File: c.Filename,
			Message:  fmt.Sprintf("group %s is not in chapter_groups.snbt", ref),
			Subjects: []string{ref}})
	}
}

// collectGroups mirrors the GROUP_IDS collection over chapter_groups.snbt:
// every valid 16-hex id in the file counts. (Python scans the raw file
// text; the document model exposes the group entries, which is where its
// ids live.)
func (st *lintState) collectGroups() {
	if st.groupsDone {
		return
	}
	st.groupsDone = true
	st.groups = map[string]bool{}
	for _, g := range st.book.Groups {
		walk(g.Doc(), false, func(comp *snbt.Compound, _ bool) {
			if id, ok := quotedField(comp, "id"); ok && validID(id) {
				st.groups[id] = true
			}
		})
	}
}

// lintUnloadable mirrors R13 over the re-emitted text, via
// ids.ScanUnloadable (the ftb_ids.find_unloadable port): a high-bit id is
// discarded and regenerated by FTB Quests on load, dropping the chapter's
// group and orphaning its lang keys — the hardest failure a book can carry.
// The line is the id's first occurrence in that file; the Python oracle
// concatenates all lang files first, so its lang line numbers are offset by
// the earlier files (a difference only visible with more than one locale).
func (st *lintState) lintUnloadable(file string, text []byte) {
	for _, id := range ids.ScanUnloadable(string(text)) {
		line := 0
		if idx := strings.Index(string(text), id); idx >= 0 {
			line = lineAt(text, idx)
		}
		st.add(Finding{Rule: R13, Severity: Hard, File: file, Line: line,
			Message:  fmt.Sprintf("id %s is >= 2^63 — FTB Quests will discard and regenerate it on load", id),
			Subjects: []string{id}})
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
