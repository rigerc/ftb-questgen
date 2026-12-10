// Package emit turns a validated spec into a donor book directory
// (PLAN.md §5, §6.6, §7 M4): chapters with canonical field order, the lang
// file for lang-style books, reward_tables/ for authored `tables:` blocks,
// and a chapter_groups.snbt — then gates its own output.
//
// The contract it works to:
//
//   - ids are COMPUTED qids (internal/qid, PLAN.md §8 Ids) — a pure
//     function of position, so the same spec builds byte-identical books;
//     no seed, no clock, no randomness (AGENTS.md #5).
//   - text placement follows the book's style (§6.3): lang-style books get
//     lang/<locale>.snbt keys from the first write, inline-style books keep
//     text in the chapter (internal/style is the adapter; the model here is
//     style-neutral).
//   - geometry is the layout oracle (§6.6): coordinates come from
//     layout.Place, and the emitter runs gates.LintBook + layout.CheckBook
//     on its own output — zero hard findings or the build fails naming the
//     finding.
//   - two write regimes (§6.2): everything emit writes is NEW content
//     through the canonical writer (snbt.Dump) via fsutil's atomic writes;
//     nothing here rewrites existing files, and a non-empty --out is
//     refused.
//
// Reference shapes: FUQ docs/MODULE-SPEC.md §4–5 (chapter/quest/qid
// allocation examples), FUQ modules/00-core reward_tables/*.snbt (table and
// entry shape: `weight` float, entry ids on the table_entry scheme with
// owner = the table number), the donor/host fixtures in testdata/books
// (inline text shapes), and skill/references/tasks-and-rewards.md (task/
// reward field suffixes: long task counts, int reward counts).
package emit

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/fsutil"
	"ftb-questgen/internal/gates"
	"ftb-questgen/internal/layout"
	"ftb-questgen/internal/qid"
	"ftb-questgen/internal/schema"
	"ftb-questgen/internal/snbt"
	"ftb-questgen/internal/spec"
	"ftb-questgen/internal/style"
)

// Options are the build's knobs.
type Options struct {
	// Module is the qid module number. 0 → spec.DefaultModule (0x70). A
	// module outside the reserved block 0x70–0x7F is a hard error here:
	// generated content must never risk a FUQ library module.
	Module int
	// Style decides where text lands. There is no auto here — the CLI's
	// --format auto resolves to a Kind before calling Build.
	Style style.Kind
	// Locale is the lang file for lang-style books ("en_us").
	Locale string
	// Dir is the donor book directory to write. A non-empty existing
	// directory is refused (nothing here rewrites existing files, §6.2).
	Dir string
}

// Result reports one build.
type Result struct {
	Dir      string
	Files    []string // written files, book-relative, sorted
	Chapters int
	Quests   int
	Tables   int
	// Findings are the gate's WARN findings (informational; hard findings
	// fail the build instead).
	Findings []gates.Finding
}

// Build writes the donor book for sp and returns the result. Hard gate
// findings fail the build with an error naming them.
func Build(sp *spec.Spec, opts Options) (Result, error) {
	res := Result{Dir: opts.Dir}
	if sp == nil {
		return res, fmt.Errorf("emit: nil spec")
	}
	if opts.Dir == "" {
		return res, fmt.Errorf("emit: no output directory")
	}

	// Build runs the validation itself so it is safe to call directly (the
	// CLI has already shown the findings; this is the library contract).
	if errs := spec.Validate(sp); len(errs) > 0 {
		return res, fmt.Errorf("emit: spec is not valid:\n%s", joinErrors(errs))
	}

	module := opts.Module
	if module == 0 {
		module = spec.DefaultModule
	}
	if module < qid.ReservedMin || module > qid.ReservedMax {
		return res, fmt.Errorf("emit: module %d is outside the reserved block for generated content (0x70–0x7F); generated ids must never risk a FUQ library module", module)
	}
	locale := opts.Locale
	if locale == "" {
		locale = spec.DefaultLocale
	}

	// --- ids and coordinates, assigned from position (document order) ---
	tables, err := assignTables(sp, module)
	if err != nil {
		return res, err
	}
	ids, err := assignIDs(sp, module)
	if err != nil {
		return res, err
	}
	if err := assignTableEntries(tables, ids, module); err != nil {
		return res, err
	}

	enc := style.NewEncoder(opts.Style)

	// --- out dir --------------------------------------------------------
	if err := prepareOut(opts.Dir); err != nil {
		return res, err
	}
	if err := os.MkdirAll(filepath.Join(opts.Dir, "chapters"), 0o755); err != nil {
		return res, fmt.Errorf("emit: %w", err)
	}

	// --- chapters -------------------------------------------------------
	var written []string
	texts := make([]style.Text, len(sp.Chapters))
	for ci, c := range sp.Chapters {
		doc := chapterDoc(c, ci, ids.chapterIDs[ci], ids.groupIDs[ci])
		text := chapterText(c)
		texts[ci] = text
		for qi, q := range c.Quests {
			qdoc := questDoc(q, ids)
			// Coordinates come from the layout oracle (§6.6).
			p := ids.placements[ci][qi]
			setDouble(qdoc, "x", p.X)
			setDouble(qdoc, "y", p.Y)
			enc.Quest(qdoc, text.Quests[qi])
			appendQuest(doc, qdoc)
		}
		enc.Chapter(doc, text)
		name := c.Filename + ".snbt"
		if err := writeCanonical(filepath.Join(opts.Dir, "chapters", name), doc); err != nil {
			return res, err
		}
		written = append(written, filepath.Join("chapters", name))
	}

	// --- chapter groups ---------------------------------------------------
	groupsDoc := groupsDoc(ids, texts, enc)
	if err := writeCanonical(filepath.Join(opts.Dir, "chapter_groups.snbt"), groupsDoc); err != nil {
		return res, err
	}
	written = append(written, "chapter_groups.snbt")

	// --- reward tables ----------------------------------------------------
	if len(tables.order) > 0 {
		if err := os.MkdirAll(filepath.Join(opts.Dir, "reward_tables"), 0o755); err != nil {
			return res, fmt.Errorf("emit: %w", err)
		}
		for _, t := range tables.order {
			name := t.filename + ".snbt"
			if err := writeCanonical(filepath.Join(opts.Dir, "reward_tables", name), tableDoc(t)); err != nil {
				return res, err
			}
			written = append(written, filepath.Join("reward_tables", name))
		}
	}

	// --- lang ---------------------------------------------------------------
	if entries := enc.LangEntries(); len(entries) > 0 {
		if err := os.MkdirAll(filepath.Join(opts.Dir, "lang"), 0o755); err != nil {
			return res, fmt.Errorf("emit: %w", err)
		}
		langDoc := langDocument(entries)
		name := locale + ".snbt"
		if err := writeCanonical(filepath.Join(opts.Dir, "lang", name), langDoc); err != nil {
			return res, err
		}
		written = append(written, filepath.Join("lang", name))
	}

	sort.Strings(written)
	res.Files = written
	res.Chapters = len(sp.Chapters)
	res.Quests = countQuests(sp)
	res.Tables = len(tables.order)

	// --- the gate: the build answers for its own output (§6.6, §6.8) ------
	if err := gate(&res, opts); err != nil {
		return res, err
	}
	return res, nil
}

// gate loads what was just written and runs the lint and the geometry
// check. Zero hard findings or the build fails naming them.
func gate(res *Result, opts Options) error {
	b, err := book.Load(opts.Dir)
	if err != nil {
		return fmt.Errorf("emit: reload for gating: %w", err)
	}
	findings := gates.LintBook(b)
	findings = append(findings, layout.CheckBook(b)...)
	var hards []gates.Finding
	for _, f := range findings {
		if f.Severity == gates.Hard {
			hards = append(hards, f)
		} else {
			res.Findings = append(res.Findings, f)
		}
	}
	if len(hards) > 0 {
		lines := make([]string, len(hards))
		for i, f := range hards {
			lines[i] = f.String()
		}
		return fmt.Errorf("emit: %d hard finding(s) in the built book:\n%s", len(hards), strings.Join(lines, "\n"))
	}
	return nil
}

// prepareOut refuses to write into a non-empty directory: emit creates new
// files only (the two-regime policy, §6.2).
func prepareOut(dir string) error {
	fi, err := os.Stat(dir)
	switch {
	case os.IsNotExist(err):
		return nil
	case err != nil:
		return fmt.Errorf("emit: %w", err)
	case !fi.IsDir():
		return fmt.Errorf("emit: %s is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("emit: %w", err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("emit: %s is not empty — build writes new books only, it does not rewrite existing files", dir)
	}
	return nil
}

// writeCanonical dumps one new file through the canonical writer with an
// atomic write (fsutil owns every byte that reaches disk).
func writeCanonical(path string, doc *snbt.Compound) error {
	if err := fsutil.WriteFileAtomic(path, snbt.Dump(doc), 0o644); err != nil {
		return fmt.Errorf("emit: write %s: %w", path, err)
	}
	return nil
}

// -----------------------------------------------------------------------
// document builders

func chapterDoc(c *spec.Chapter, position int, chapterID, groupID string) *snbt.Compound {
	doc := &snbt.Compound{}
	setBool(doc, "default_hide_dependency_lines", c.HideDeps)
	setString(doc, "default_quest_shape", c.DefaultShape) // "" is FTB's default; FUQ's canonical chapter carries the field
	setString(doc, "filename", c.Filename)
	setString(doc, "group", groupID)
	if c.Icon != "" {
		setIcon(doc, "icon", c.Icon)
	}
	setString(doc, "id", chapterID)
	setEmptyList(doc, "images")
	setInt(doc, "order_index", position)
	setEmptyList(doc, "quest_links")
	setEmptyList(doc, "quests")
	return doc
}

func questDoc(q *spec.Quest, ids *buildIDs) *snbt.Compound {
	doc := &snbt.Compound{}
	if len(q.Dependencies) > 0 {
		deps := &snbt.List{}
		for _, d := range q.Dependencies {
			sc := snbt.NewString(ids.questIDs[d])
			deps.Items = append(deps.Items, snbt.Item{Value: &sc})
		}
		setField(doc, "dependencies", deps)
	}
	if q.Icon != "" {
		setIcon(doc, "icon", q.Icon)
	}
	setString(doc, "id", ids.questIDs[q.ID])
	if len(q.Rewards) > 0 {
		rewards := &snbt.List{}
		for _, r := range q.Rewards {
			rewards.Items = append(rewards.Items, snbt.Item{Value: objectDoc(r, ids, false)})
		}
		setField(doc, "rewards", rewards)
	}
	if q.Shape != "" {
		setString(doc, "shape", q.Shape)
	}
	if q.SizeSet && q.Size != 1 {
		setDouble(doc, "size", q.Size)
	}
	if len(q.Tasks) > 0 {
		tasks := &snbt.List{}
		for _, t := range q.Tasks {
			tasks.Items = append(tasks.Items, snbt.Item{Value: objectDoc(t, ids, false)})
		}
		setField(doc, "tasks", tasks)
	}
	return doc
}

// objectDoc writes one task/reward/table-entry object from the registry
// model. Table entries (inTable) take the FUQ library form: no `type` for
// plain item entries, a float `weight` always, and item payloads in the
// object form the FUQ reward tables write. Every object carries its
// computed id (lookup in ids; ids holds every object of the build).
//
// Number suffixes come from the registry, not the decoded value: a task
// `count` serialises as a long (`count: 8L`), a reward `count` as a plain
// int (`count: 16`) — the reference's shapes, applied on write.
func objectDoc(o *spec.Object, ids *buildIDs, inTable bool) *snbt.Compound {
	doc := &snbt.Compound{}
	setString(doc, "id", ids.objectID(o))
	if !inTable || o.Type != "item" {
		setString(doc, "type", o.Type)
	}
	if inTable {
		if f, ok := o.Field("weight"); ok {
			w, _ := f.Value.(spec.Float)
			setFloat(doc, "weight", float64(w))
		} else {
			setFloat(doc, "weight", 1)
		}
	}
	for _, f := range o.Fields {
		if f.Name == "table" {
			continue // table refs are written as table_id below
		}
		shape := registryShape(o, f.Name)
		switch v := f.Value.(type) {
		case spec.String:
			setString(doc, f.Name, string(v))
		case spec.Int:
			switch shape {
			case schema.ShapeLong:
				setLong(doc, f.Name, int64(v))
			case schema.ShapeFloat:
				setFloat(doc, f.Name, float64(v))
			default:
				setInt(doc, f.Name, int(v))
			}
		case spec.Float:
			setFloat(doc, f.Name, float64(v))
		case spec.Bool:
			setBool(doc, f.Name, bool(v))
		case *spec.Item:
			setItemObject(doc, f.Name, v)
		case *spec.ItemRef:
			if inTable {
				// Reward-table entries carry the FUQ library form:
				// item as an object, the stack count on the entry.
				itemID, _, _ := o.ItemOfNamed(f.Name)
				setEntryItem(doc, f.Name, itemID)
			} else if v.Obj != nil {
				setItemObject(doc, f.Name, v.Obj)
			} else {
				setString(doc, f.Name, v.ID)
			}
		case spec.Triple:
			list := &snbt.List{}
			for _, n := range []int64{v.X, v.Y, v.Z} {
				sc := snbt.NewInt(int(n))
				list.Items = append(list.Items, snbt.Item{Value: &sc})
			}
			setField(doc, f.Name, list)
		}
	}
	// Table-backed rewards: the spec's `table` name becomes the table id's
	// signed long, the game's reference form (PLAN.md §6.13; FUQ writes
	// `table_id: <n>L`).
	if f, ok := o.Field("table"); ok {
		name := string(f.Value.(spec.String))
		setLong(doc, "table_id", ids.tableLong[name])
	}
	return doc
}

// registryShape looks a field's shape up in the registry; pass-through
// fields (auto/team_reward) come from PassThrough, and anything the
// registry does not know (emit-side fields like table-entry weight) falls
// back by the value's own type.
func registryShape(o *spec.Object, name string) schema.Shape {
	ty, ok := schema.Lookup(o.Kind, o.Type)
	if ok {
		if f, found := ty.Field(name); found {
			return f.Shape
		}
	}
	for _, f := range schema.PassThrough(o.Kind) {
		if f.Name == name {
			return f.Shape
		}
	}
	return "" // caller falls back by value type
}

func tableDoc(t *builtTable) *snbt.Compound {
	doc := &snbt.Compound{}
	setString(doc, "filename", t.filename)
	if t.spec.Icon != "" {
		setIcon(doc, "icon", t.spec.Icon)
	}
	setString(doc, "id", t.hex)
	setInt(doc, "loot_size", lootSize(t.spec))
	setInt(doc, "order_index", t.number)
	rewards := &snbt.List{}
	for _, e := range t.spec.Rewards {
		rewards.Items = append(rewards.Items, snbt.Item{Value: objectDoc(e, t.ids, true)})
	}
	setField(doc, "rewards", rewards)
	if t.spec.Title != "" {
		setString(doc, "title", t.spec.Title)
	}
	if t.spec.UseTitleSet {
		setBool(doc, "use_title", t.spec.UseTitle)
	}
	return doc
}

func groupsDoc(ids *buildIDs, texts []style.Text, enc style.Encoder) *snbt.Compound {
	root := &snbt.Compound{}
	list := &snbt.List{}
	for ci := range ids.groupIDs {
		g := &snbt.Compound{}
		setString(g, "id", ids.groupIDs[ci])
		setInt(g, "order_index", ci+1) // FUQ's chapter_groups use 1-based order_index
		list.Items = append(list.Items, snbt.Item{Value: g})
		// Group titles follow the book's style via the encoder: inline
		// books keep them in chapter_groups.snbt, lang-style books put
		// chapter_group.<id>.title in lang (the game migrates both ways).
		// Without one the group header renders blank (gates R18); the
		// templated fallback lives in chapterText.
		enc.Group(g, texts[ci].GroupTitle)
	}
	setField(root, "chapter_groups", list)
	return root
}

func langDocument(entries []style.Entry) *snbt.Compound {
	doc := &snbt.Compound{}
	for _, e := range entries {
		setField(doc, e.Key, e.Value)
	}
	return doc
}

func setItemObject(doc *snbt.Compound, key string, item *spec.Item) {
	obj := &snbt.Compound{}
	count := int64(1)
	if item.Count != nil {
		count = *item.Count
	}
	sc := snbt.NewInt(int(count))
	obj.Fields = append(obj.Fields, snbt.Field{Key: "count", KeyRaw: "count", Infix: " ", Value: &sc})
	id := snbt.NewString(item.ID)
	obj.Fields = append(obj.Fields, snbt.Field{Key: "id", KeyRaw: "id", Infix: " ", Value: &id})
	setField(doc, key, obj)
}

// setEntryItem writes a reward-table entry's item payload in the FUQ
// library form: `item: { count: 1, id: "…" }` — the entry's own `count`
// field (written from the object's fields) carries the stack size.
func setEntryItem(doc *snbt.Compound, key, itemID string) {
	obj := &snbt.Compound{}
	sc := snbt.NewInt(1)
	obj.Fields = append(obj.Fields, snbt.Field{Key: "count", KeyRaw: "count", Infix: " ", Value: &sc})
	id := snbt.NewString(itemID)
	obj.Fields = append(obj.Fields, snbt.Field{Key: "id", KeyRaw: "id", Infix: " ", Value: &id})
	setField(doc, key, obj)
}

func setIcon(doc *snbt.Compound, key, itemID string) {
	obj := &snbt.Compound{}
	setString(obj, "id", itemID)
	setField(doc, key, obj)
}

func lootSize(t *spec.Table) int {
	if t.LootSize > 0 {
		return t.LootSize
	}
	return 1
}

func countQuests(sp *spec.Spec) int {
	n := 0
	for _, c := range sp.Chapters {
		n += len(c.Quests)
	}
	return n
}

func joinErrors(errs []error) string {
	lines := make([]string, len(errs))
	for i, e := range errs {
		lines[i] = e.Error()
	}
	return strings.Join(lines, "\n")
}
