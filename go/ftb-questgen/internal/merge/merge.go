// Package merge merges donor chapters into a copy of an existing FTB Quests
// book (M5 of PLAN.md §7, rewards epic ftb-ques-4vq.4). One command for the
// whole job, mirroring the Python oracle skill/scripts/merge_book.py:
//
//   - the TARGET BOOK DIRECTORY IS NEVER WRITTEN IN PLACE — the merged
//     result is written to a copy (Options.Out); data.snbt is never written
//     by merge (byte-identical passthrough, §6.9);
//   - the donor is gated first (lint R1–R13 and geometry L1–L10; hard
//     findings refuse — a broken donor is fixed before the merge, not after);
//   - referenced donor reward tables copy in ID-PRESERVING: same id + same
//     parsed content reuses the target's file, same id + different content
//     is a hard error (never silently re-id or overwrite); unreferenced
//     donor tables are dropped AND reported; the merged result must lint
//     clean incl. R8 (table refs resolve);
//   - a qid-scheme donor keeps its ids with CONSERVATIVE renumbering only
//     (internal/qid.ChapterRemap: ids already correct for their slot are
//     kept, so player progress survives re-merges); a foreign donor is
//     restamped on the seeded sha256 path (internal/ids.Restamp —
//     restamp_book.py --seed is the oracle);
//   - an existing chapter group with the same title is reused, not
//     duplicated; order_index is bumped so merged chapters sort after the
//     existing ones inside their group;
//   - backups are written OUTSIDE the book, UTC-timestamped, numeric suffix
//     on collision (§6.9); a re-merge (the same donor chapter twice) is
//     refused with a clear error; the command refuses while the target
//     instance's client is running (bridge port probe, §4 — never a process
//     list, AGENTS.md #3).
//
// Write policy (§6.2/§6.4, the M5 row): untouched files stay byte-identical
// (the copy step is a raw byte copy); files merge touches (merged chapters,
// chapter_groups.snbt, lang) converge to the canonical writer's
// alphabetical-key output, with the file's dominant line ending — new files
// (merged chapters, new lang files) take the book's majority ending, like
// the Python oracle's book_newline.
//
// Reference behavior: skill/scripts/merge_book.py, read as oracle, never
// ported as code (§0).
package merge

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/fsutil"
	"ftb-questgen/internal/gates"
	"ftb-questgen/internal/layout"
	"ftb-questgen/internal/snbt"
)

// ErrLiveClient marks the live-client refusal — the CLI maps it to exit
// code 3 (the oracle's code for "stop the client first").
var ErrLiveClient = errors.New("the target instance's client is running")

// Options are the merge's knobs. Selection mirrors merge_book.py: Only for a
// prepared donor (empty = every donor chapter), Chapter/Title for an explicit
// pick against a raw donor (stem, filename field, or title).
type Options struct {
	// Book is the target book directory. It is read but never written.
	Book string
	// Donor is the donor book directory (built by emit, or any loaded book).
	Donor string
	// Out is where the merged result goes: a copy of Book with the donor
	// merged in. A directory that does not exist yet is created as the copy;
	// an existing book directory is merged into as-is (that is how a re-merge
	// becomes detectable). Out == Book is refused.
	Out string

	// Only limits a prepared donor to these chapter stems / filename fields
	// (empty = all donor chapters).
	Only []string
	// Chapter selects one donor chapter by file stem, filename field, or
	// exact (case-insensitive) title; the chapter with the most quests wins
	// a title tie, as in the oracle.
	Chapter string
	// Title selects one donor chapter by case-insensitive title regex; the
	// chapter with the most quests wins when a mod name also appears
	// elsewhere in the titles, as in the oracle.
	Title string

	// Seed is the restamp seed for a FOREIGN donor (non-qid-scheme ids).
	// It is required there — unseeded minting is not deterministic and the
	// merge must be reproducible (AGENTS.md #5). A qid-scheme donor ignores
	// it: ids are computed from position, not minted.
	Seed string

	// Force proceeds even when the target instance's client looks live.
	Force bool
	// DryRun prints the plan and writes nothing.
	DryRun bool

	// Now is the clock for backup stamps and the runtime.json freshness
	// check. Nil means time.Now in UTC; tests inject a fixed clock so the
	// backup name and the live decision are deterministic (AGENTS.md #5).
	Now func() time.Time
}

// Result reports one merge. Everything is in deterministic order.
type Result struct {
	Out    string
	Backup string // "" under DryRun (nothing was written)

	Chapters        []string // merged chapter filenames (book-relative)
	GroupsAdded     []string // group ids appended to chapter_groups.snbt
	GroupsReused    [][2]string
	TablesCopied    []string // book-relative reward_tables files copied in
	TablesReused    []string // donor tables whose target twin was kept
	TablesDropped   []string // donor tables referenced by no selected chapter
	LangKeysAdded   int
	LangKeysDropped int // donor lang keys for content that was not merged
	Warnings        []string
}

func (r *Result) warn(msg string) {
	r.Warnings = append(r.Warnings, "WARN "+msg)
}

// Run performs the merge. It returns a non-nil error on every refusal —
// with the reason in the message — and writes nothing unless every gate
// passed.
func Run(opts Options) (Result, error) {
	res := Result{}
	if opts.Book == "" || opts.Donor == "" || opts.Out == "" {
		return res, fmt.Errorf("merge: Book, Donor and Out are all required")
	}
	if filepath.Clean(opts.Out) == filepath.Clean(opts.Book) {
		return res, fmt.Errorf("merge: --out %s is the target book itself — the target is never written in place; pass a separate copy directory", opts.Book)
	}

	// --- load both books ------------------------------------------------
	target, err := book.Load(opts.Book)
	if err != nil {
		return res, fmt.Errorf("merge: target: %w", err)
	}
	donor, err := book.Load(opts.Donor)
	if err != nil {
		return res, fmt.Errorf("merge: donor: %w", err)
	}

	// The merge destination decides the checks: a fresh Out is a copy of the
	// target (created below, after every gate passed); an existing Out is
	// merged into as-is — which is what makes a re-merge detectable (its
	// chapters and tables already carry the earlier merge).
	outIsBook := looksLikeBook(opts.Out)
	if !outIsBook {
		if _, err := os.Stat(opts.Out); err == nil {
			return res, fmt.Errorf("merge: --out %s exists but is not a book directory", opts.Out)
		}
	}
	var base *book.Book
	if outIsBook {
		base, err = book.Load(opts.Out)
		if err != nil {
			return res, fmt.Errorf("merge: out: %w", err)
		}
	} else {
		base = target
	}

	// --- selection -------------------------------------------------------
	selected, err := selectChapters(donor, opts)
	if err != nil {
		return res, err
	}

	// --- refusals, in the oracle's order -----------------------------------
	// The live check comes first (the game re-saves the book on exit).
	if !opts.Force {
		if live, why := liveClient(opts.Book, opts.Now); live {
			return res, fmt.Errorf("merge: %w: %s — stop the client first; pass Force to override", ErrLiveClient, why)
		}
	}

	// The donor gate: never merge a book that is already broken (the
	// oracle's "donor has hard lint findings — fix or re-prep it").
	// R8 is excepted, deliberately: a donor chapter may reference a reward
	// table that lives in the TARGET (4vq.4 — tables are the target's
	// library as much as the donor's), so in isolation the donor's R8 can
	// hard-fire on a reference the merge resolves. The merge's own table
	// step (planTables) is the authority: it resolves every referenced long
	// against donor ∪ target and refuses dangling ones.
	if hards := gates.HardFindings(gates.LintBook(donor)); len(hards) > 0 {
		var kept []gates.Finding
		for _, f := range hards {
			if f.Rule == gates.R8 {
				continue
			}
			kept = append(kept, f)
		}
		if len(kept) > 0 {
			return res, hardError("donor has hard lint findings — fix or re-emit it (R8 is checked against the target's tables below)", kept)
		}
	}
	if hards := gates.HardFindings(layout.CheckBook(donor)); len(hards) > 0 {
		return res, hardError("donor has hard layout findings", hards)
	}

	// --- id path: qid-scheme donor (conservative renumbering) or foreign
	// donor (seeded restamp) ---------------------------------------------
	transformed, remap, err := transformChapters(selected, donor, opts.Seed)
	if err != nil {
		return res, err
	}

	// Re-merge: the same donor chapter twice is refused by filename — the
	// book would otherwise grow a duplicate chapter file.
	for _, t := range transformed {
		if stem := targetChapterFilename(base, t.Name); stem != "" {
			return res, fmt.Errorf("merge: donor chapter %q already exists in the target book as %s.snbt — merging the same donor chapter twice is refused (the previous merge already added it)", t.Name, stem)
		}
	}
	// Id collision (the oracle's check, selected chapters only — fixes doc
	// C4): chapter/quest/task/reward/image ids the target already carries.
	// Group ids are owned by the group step (reuse-by-title, join-by-id,
	// add), so a donor group id equal to a target group id is legitimate —
	// the oracle's whole-tree check made its own join-by-id branch
	// unreachable for a populated target group (documented delta).
	if coll := idCollisions(transformed, base); len(coll) > 0 {
		return res, fmt.Errorf("merge: donor id(s) collide with the existing book: %s — a re-merge is refused (foreign donor: use a different --seed; qid donor: this module is already merged)", strings.Join(coll, " "))
	}

	// --- reward tables (4vq.4): decisions before anything is written ------
	tables, err := planTables(transformed, base, donor)
	if err != nil {
		return res, err
	}

	// --- groups: reuse by title, otherwise add ----------------------------
	plan, err := planGroups(transformed, base, donor, res.warn)
	if err != nil {
		return res, err
	}

	// --- order_index: bump so merged chapters sort after existing ones ----
	bumpOrders(transformed, base)

	if opts.DryRun {
		describe(opts.Out, len(transformed), plan, tables)
		return res, nil
	}

	// --- copy target -> out (raw bytes; untouched files stay identical) ----
	// Only for a fresh out: an existing out book is merged into as-is (its
	// state is what a re-merge check and the group step read).
	if !outIsBook {
		if err := copyBook(opts.Book, opts.Out); err != nil {
			return res, fmt.Errorf("merge: copy target: %w", err)
		}
	}
	res.Out = opts.Out

	// --- backup OUTSIDE the book, before the first write (§6.9) -----------
	// Overwritten: chapter_groups.snbt (when groups are added) and each lang
	// file that will gain keys. Added: the donor chapters.
	var overwritten []string
	if len(plan.Add) > 0 {
		// Back up the groups file only when the target has one: an
		// inline-style target (or any book without chapter_groups.snbt)
		// gets a created file — nothing to back up (M9: a 1.20-style
		// book without groups is a normal merge target).
		if _, err := os.Stat(filepath.Join(opts.Out, "chapter_groups.snbt")); err == nil {
			overwritten = append(overwritten, "chapter_groups.snbt")
		}
	}
	if base.Style() == book.StyleLang && len(donor.Lang) > 0 {
		keepID := mergedIDs(remap)
		for _, lf := range donor.Lang {
			if langFileTouched(lf, remap, keepID, plan, base) {
				overwritten = append(overwritten, filepath.Join("lang", lf.Locale+".snbt"))
			}
		}
	}
	added := map[string]string{} // chapter stem -> donor chapter file
	for _, t := range transformed {
		for _, c := range donor.Chapters {
			if c.Doc() == t.Doc {
				added[t.Name] = filepath.Join(opts.Donor, "chapters", c.Filename)
				break
			}
		}
	}
	backup, err := makeBackup(opts.Out, opts.Now, overwritten, added)
	if err != nil {
		return res, fmt.Errorf("merge: backup: %w", err)
	}
	res.Backup = backup

	// --- write -------------------------------------------------------------
	// Merged chapters: new files, canonical dump, the book's majority
	// ending (the oracle's book_newline policy — a CRLF book stays CRLF).
	bookNL := bookNewline(opts.Book)
	for _, t := range transformed {
		path := filepath.Join(opts.Out, "chapters", t.Name+".snbt")
		if err := writeCanonical(path, t.Doc, bookNL); err != nil {
			return res, err
		}
		res.Chapters = append(res.Chapters, filepath.Join("chapters", t.Name+".snbt"))
	}

	// Groups: append entries, rewrite chapter_groups.snbt (touched →
	// canonical dump, the file's own dominant ending).
	if len(plan.Add) > 0 {
		setGroupsList(plan.GroupsDoc, plan.Add)
		path := filepath.Join(opts.Out, "chapter_groups.snbt")
		if err := writeCanonical(path, plan.GroupsDoc, fileNewline(path)); err != nil {
			return res, err
		}
		res.GroupsAdded = plan.AddIDs
	}

	// Lang: donor keys merge into the target's lang file(s) following the
	// book's style; existing keys always win.
	langDelta, err := mergeLang(transformed, plan, remap, donor, base, opts.Out, res.warn)
	if err != nil {
		return res, err
	}
	res.LangKeysAdded = langDelta.Added
	res.LangKeysDropped = langDelta.Dropped

	// Tables: copied donor tables go in byte-identical (untouched files).
	if len(tables.Copy) > 0 {
		if err := os.MkdirAll(filepath.Join(opts.Out, "reward_tables"), 0o755); err != nil {
			return res, fmt.Errorf("merge: %w", err)
		}
	}
	for _, t := range tables.Copy {
		data, err := os.ReadFile(filepath.Join(opts.Donor, "reward_tables", t.DonorFile+".snbt"))
		if err != nil {
			return res, fmt.Errorf("merge: read donor table: %w", err)
		}
		if err := fsutil.WriteFileAtomic(filepath.Join(opts.Out, "reward_tables", t.DonorFile+".snbt"), data, 0o644); err != nil {
			return res, fmt.Errorf("merge: write %s: %w", t.DonorFile+".snbt", err)
		}
		res.TablesCopied = append(res.TablesCopied, filepath.Join("reward_tables", t.DonorFile+".snbt"))
	}
	for _, t := range tables.Reuse {
		res.TablesReused = append(res.TablesReused, t.HostFile)
	}
	for _, t := range tables.Drop {
		res.TablesDropped = append(res.TablesDropped, t.DonorFile)
	}
	res.GroupsReused = plan.Reused
	if len(tables.Drop) > 0 {
		stems := make([]string, 0, len(tables.Drop))
		for _, t := range tables.Drop {
			stems = append(stems, t.DonorFile)
		}
		res.warn(fmt.Sprintf("dropped unreferenced donor table(s): %s (a merge copies what the merged chapters need)", strings.Join(stems, " ")))
	}

	// --- the gate: the merge answers for its own output --------------------
	out, err := book.Load(opts.Out)
	if err != nil {
		return res, fmt.Errorf("merge: reload merged book: %w", err)
	}
	// The group wiring actually landed (the oracle's check).
	if err := verifyGroupWiring(out, transformed); err != nil {
		return res, err
	}
	findings := gates.LintBook(out)
	findings = append(findings, layout.CheckBook(out)...)
	if hards := gates.HardFindings(findings); len(hards) > 0 {
		return res, hardError(fmt.Sprintf("merged book has %d hard finding(s)", len(hards)), hards)
	}

	return res, nil
}

// transformedChapter is one selected donor chapter after its id path ran:
// ids already remapped, filename decided, document ready to dump.
type transformedChapter struct {
	Name string         // output chapter file stem
	Doc  *snbt.Compound // the transformed document
}

// looksLikeBook reports whether dir already holds a book (the same probe
// cmd's resolveFormat uses).
func looksLikeBook(dir string) bool {
	for _, name := range []string{"chapters", "lang", "reward_tables", "chapter_groups.snbt", "data.snbt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

// hardError renders hard findings the way the CLI prints them.
func hardError(head string, hards []gates.Finding) error {
	lines := make([]string, len(hards))
	for i, f := range hards {
		lines[i] = "  " + f.String()
	}
	return fmt.Errorf("merge: %s:\n%s", head, strings.Join(lines, "\n"))
}

// targetChapterFilename returns the target chapter file stem whose stem or
// filename FIELD equals name (the two forms the game and the lint key on).
func targetChapterFilename(b *book.Book, name string) string {
	for _, c := range b.Chapters {
		stem := strings.TrimSuffix(c.Filename, ".snbt")
		if stem == name {
			return stem
		}
		if fn := scalarText(c.Doc(), "filename"); fn != "" && fn == name {
			return stem
		}
	}
	return ""
}

// idCollisions returns ids the selected donor chapters share with target
// objects, sorted, capped at six in the message. Donor group-field ids that
// resolve to an existing target group are excluded (the group step owns
// them).
func idCollisions(ts []*transformedChapter, target *book.Book) []string {
	hostGroups := map[string]bool{}
	for _, g := range target.Groups {
		if id := g.ID(); id != "" {
			hostGroups[id] = true
		}
	}
	targetIDs := map[string]bool{}
	for _, c := range target.Chapters {
		targetIDs[c.ID()] = true
		collectIDs(c.Doc(), targetIDs)
	}
	donorIDs := map[string]bool{}
	for _, t := range ts {
		collectIDs(t.Doc, donorIDs)
	}
	for _, t := range ts {
		if gid, ok := chapterGroupField(t.Doc); ok && hostGroups[gid] {
			donorIDs[gid] = false // a legitimate group join, not a collision
		}
	}
	var coll []string
	for id, on := range donorIDs {
		if on && targetIDs[id] {
			coll = append(coll, id)
		}
	}
	sort.Strings(coll)
	if len(coll) > 6 {
		coll = append(coll[:6], fmt.Sprintf("(+%d more)", len(coll)-6))
	}
	return coll
}

// chapterGroupField returns the chapter's group id and whether the field is
// present (the "-"/"#" no-id forms read as "" and are skipped).
func chapterGroupField(doc *snbt.Compound) (string, bool) {
	t := scalarText(doc, "group")
	if t == "" || t == "-" || strings.HasPrefix(t, "#") {
		return "", false
	}
	return t, true
}

// collectIDs gathers every string scalar in the tree whose decoded text is a
// well-formed 16-hex id (upper or lower case) into on. This is exactly the
// domain qid.RemapTree substitutes, so it is the id set a donor tree can
// carry.
func collectIDs(v snbt.Value, on map[string]bool) {
	switch x := v.(type) {
	case *snbt.Compound:
		for i := range x.Fields {
			if s, ok := x.Fields[i].Value.(*snbt.Scalar); ok && s.Kind == snbt.KindString {
				if isHexID(s.Text()) {
					on[s.Text()] = true
					continue
				}
			}
			collectIDs(x.Fields[i].Value, on)
		}
	case *snbt.List:
		for i := range x.Items {
			if s, ok := x.Items[i].Value.(*snbt.Scalar); ok && s.Kind == snbt.KindString {
				if isHexID(s.Text()) {
					on[s.Text()] = true
					continue
				}
			}
			collectIDs(x.Items[i].Value, on)
		}
	}
}

func isHexID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'F' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// bumpOrders sets order_index the way the oracle does: per final group, a
// merged chapter that does not sort after the existing ones is bumped to
// ceiling+1; later merged chapters of the same group stack on top.
func bumpOrders(ts []*transformedChapter, target *book.Book) {
	ceil := map[string]int{}
	for _, c := range target.Chapters {
		gid, ok := chapterGroupField(c.Doc())
		if !ok {
			continue
		}
		if o, ok := chapterOrderIndex(c.Doc()); ok && o > ceil[gid] {
			ceil[gid] = o
		}
	}
	for _, t := range ts {
		final := "0000000000000000"
		if gid, ok := chapterGroupField(t.Doc); ok {
			final = gid
		}
		wanted := 0
		if o, ok := chapterOrderIndex(t.Doc); ok {
			wanted = o
		}
		if wanted <= ceil[final] {
			wanted = ceil[final] + 1
		}
		ceil[final] = wanted
		setIntField(t.Doc, "order_index", wanted)
	}
}

func chapterOrderIndex(doc *snbt.Compound) (int, bool) {
	v, ok := doc.Get("order_index")
	if !ok {
		return 0, false
	}
	s, ok := v.(*snbt.Scalar)
	if !ok {
		return 0, false
	}
	n, err := s.Int64()
	if err != nil {
		return 0, false
	}
	return int(n), true
}

// setIntField / setStringField replace-or-append a scalar field on an edited
// document. The canonical dump sorts fields anyway; the trivia fields stay
// zero because Dump renders purely from keys and values.
func setIntField(doc *snbt.Compound, key string, v int) {
	sc := snbt.NewInt(v)
	setField(doc, key, &sc)
}

func setStringField(doc *snbt.Compound, key, s string) {
	sc := snbt.NewString(s)
	setField(doc, key, &sc)
}

func setField(doc *snbt.Compound, key string, v snbt.Value) {
	for i := range doc.Fields {
		if doc.Fields[i].Key == key {
			doc.Fields[i].Value = v
			doc.Fields[i].KeyRaw = key
			return
		}
	}
	doc.Fields = append(doc.Fields, snbt.Field{Key: key, KeyRaw: key, Infix: " ", Value: v})
}

// copyBook copies src into dst, raw: every regular file byte-identical, no
// symlinks followed (§4). This is what makes "untouched files byte-identical"
// true by construction, including data.snbt — merge never rewrites it.
func copyBook(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if !d.Type().IsDir() {
				return fs.SkipDir // a symlinked dir is never followed (§4)
			}
			if rel == "." {
				return os.MkdirAll(dst, 0o755)
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return nil // symlinks and oddities are skipped, never followed
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := fsutil.WriteFileAtomic(filepath.Join(dst, rel), data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", rel, err)
		}
		return nil
	})
}

// describe prints the plan the way the oracle prints a dry run.
func describe(out string, n int, plan *groupPlan, tables *tablePlan) {
	fmt.Printf("merge %d chapter(s) into %s (dry run — nothing written)\n", n, out)
	if len(plan.AddIDs) > 0 {
		fmt.Printf("  groups to add: %d\n", len(plan.AddIDs))
	}
	for _, r := range plan.Reused {
		fmt.Printf("  group: reusing existing %s for %s\n", r[1], r[0])
	}
	for _, t := range tables.Copy {
		fmt.Printf("  table: copy %s (id %s)\n", t.DonorFile, t.Hex)
	}
	for _, t := range tables.Reuse {
		fmt.Printf("  table: reuse host %s for donor id %s\n", t.HostFile, t.Hex)
	}
	if len(tables.Drop) > 0 {
		fmt.Printf("  table: %d unreferenced donor table(s) dropped\n", len(tables.Drop))
	}
}
