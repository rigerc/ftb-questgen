package merge

// The id path (PLAN §6.5, §8 Ids): two schemes, chosen per selected chapter
// by the donor's chapter id.
//
//   - qid scheme (internal/qid: library marker 7B, module in the reserved
//     generated-content block 0x70–0x7F): the chapter is remapped with
//     qid.ChapterRemap on its OWN module/chapter slot — the conservative
//     renumbering rule. An id already correct for its module/chapter/slot
//     is kept (identity), so a re-merge or a grown chapter renumbers only
//     what moved and player progress (keyed on quest ids and quest.<id>.*
//     lang keys) survives. Non-scheme ids inside such a chapter (a mixed
//     donor) are allocated onto the scheme from position, which is the
//     scheme's own allocation rule.
//   - foreign ids (anything else): the seeded sha256 path, ids.Restamp —
//     restamp_book.py --seed is the oracle. Every 16-hex string scalar in
//     the selected chapters' trees is restamped (one remap across all
//     selected chapters, built in sorted old-id order so the result is
//     deterministic); the seed is required because unseeded minting is not
//     deterministic. A library id whose module is OUTSIDE the reserved
//     block is FUQ library content, not generated content — it takes the
//     foreign path too, because renumbering into a library module risks
//     FUQ library collisions.
//
// Table ids are uids and are NEVER restamped on either path (§6.13): a
// `table_id` long is an unquoted decimal scalar, not a string, so the tree
// remap cannot touch it.

import (
	"fmt"
	"sort"
	"strings"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/ids"
	"ftb-questgen/internal/qid"
	"ftb-questgen/internal/snbt"
)

// transformChapters runs the id path over the selected donor chapters and
// returns them ready to write. The documents are edited in place (the donor
// book is read-only for us); remap covers every old id of the selection.
func transformChapters(selected []*donorChapter, donor *book.Book, seed string) ([]*transformedChapter, map[string]string, error) {
	var out []*transformedChapter
	remap := map[string]string{}

	// --- detect the path per chapter -------------------------------------
	type decision struct {
		qidPath   bool
		module    int
		chapterNo int
	}
	decisions := make([]decision, len(selected))
	qidCount := 0
	for i, d := range selected {
		m, no, ok := qidSlot(scalarText(d.Doc, "id"))
		if ok {
			decisions[i] = decision{qidPath: true, module: m, chapterNo: no}
			qidCount++
		}
	}
	switch {
	case qidCount == len(selected):
		// every selected chapter is on the scheme — the qid path
	case qidCount == 0:
		// none are — the foreign path
	default:
		return nil, nil, fmt.Errorf("merge: donor mixes qid-scheme and foreign chapter ids — restamp or re-emit it as one or the other")
	}

	if qidCount == 0 {
		if seed == "" {
			return nil, nil, fmt.Errorf("merge: donor ids are not on the computed qid scheme (foreign donor) — pass --seed to restamp them deterministically on the seeded path")
		}
		// One remap across all selected chapters: sorted old ids, seeded
		// sha256, collisions among the new ids are an error (oracle's
		// "id collision while restamping — retry with another seed").
		oldIDs := map[string]bool{}
		for _, d := range selected {
			one := map[string]bool{}
			collectIDs(d.Doc, one)
			for id := range one {
				oldIDs[id] = true
			}
		}
		sorted := make([]string, 0, len(oldIDs))
		for id := range oldIDs {
			sorted = append(sorted, id)
		}
		sort.Strings(sorted)
		taken := map[string]bool{}
		for _, old := range sorted {
			// Uppercase the id before hashing? No: restamp_book hashes the
			// id exactly as written (ids.Restamp's contract), and our
			// fixtures/docs use the on-disk form. A lower-case id restamps
			// distinctly from its upper-case twin — exactly like Python.
			restamped := ids.Restamp(old, seed, "").Hex()
			if taken[restamped] {
				return nil, nil, fmt.Errorf("merge: id collision while restamping (%s -> %s) — retry with a different --seed", old, restamped)
			}
			taken[restamped] = true
			remap[old] = restamped
		}
	}

	// --- apply, then compute the conservative scheme remap per chapter ----
	for i, d := range selected {
		doc := d.Doc
		if decisions[i].qidPath {
			m, err := qid.ChapterRemap(doc, decisions[i].module, decisions[i].chapterNo)
			if err != nil {
				return nil, nil, fmt.Errorf("merge: donor chapter %s: %w", d.Stem, err)
			}
			for old, new := range m {
				if prev, seen := remap[old]; seen && prev != new {
					return nil, nil, fmt.Errorf("merge: id %s maps to both %s and %s across the selection — the donor is malformed", old, prev, new)
				}
				remap[old] = new
			}
		}
		qid.RemapTree(doc, remap)

		name := d.Filename
		if name == "" {
			name = d.Stem
		}
		setStringField(doc, "filename", name)
		out = append(out, &transformedChapter{Name: name, Doc: doc})
	}

	// The donor's group docs are remapped in place too, so every group id
	// downstream (group reuse/adding, lang re-keying, wiring checks) is the
	// final one.
	for _, g := range donor.Groups {
		qid.RemapTree(g.Doc(), remap)
	}

	// Distinctness across the selection: two chapters claiming one id would
	// corrupt the game's id index silently. OWNED ids only — a dependency
	// string legitimately references another chapter's quest (the spec's
	// documented cross-chapter dependencies).
	seen := map[string]string{}
	for _, t := range out {
		idsInTree := map[string]bool{}
		collectOwnedIDs(t.Doc, idsInTree)
		// Group fields legitimately differ per chapter; everything else
		// must be unique across the selection.
		if gid, ok := chapterGroupField(t.Doc); ok {
			idsInTree[gid] = false
		}
		for id, on := range idsInTree {
			if !on {
				continue
			}
			if prev, dup := seen[id]; dup {
				return nil, nil, fmt.Errorf("merge: id %s appears in donor chapters %s and %s — the donor is malformed", id, prev, t.Name)
			}
			seen[id] = t.Name
		}
	}
	return out, remap, nil
}

// collectOwnedIDs records the ids a chapter OWNS: every compound's own `id`
// field (chapter, quests, tasks, rewards, images, quest_links). Dependency
// strings are references, not ownership, and are skipped.
func collectOwnedIDs(v snbt.Value, on map[string]bool) {
	switch x := v.(type) {
	case *snbt.Compound:
		if s, ok := x.Get("id"); ok {
			if sc, ok := s.(*snbt.Scalar); ok && sc.Kind == snbt.KindString && isHexID(sc.Text()) {
				on[sc.Text()] = true
			}
		}
		for i := range x.Fields {
			if x.Fields[i].Key == "dependencies" {
				continue
			}
			collectOwnedIDs(x.Fields[i].Value, on)
		}
	case *snbt.List:
		for i := range x.Items {
			collectOwnedIDs(x.Items[i].Value, on)
		}
	}
}

// qidSlot decomposes a donor chapter id into its module and chapter number
// when the id is a computed library id inside the reserved generated-content
// block (0x70–0x7F). Anything else is not the qid path.
func qidSlot(hex string) (int, int, bool) {
	if !qid.IsLibraryID(hex) {
		return 0, 0, false
	}
	p, err := qid.Parse(hex)
	if err != nil {
		return 0, 0, false
	}
	if p.Module < qid.ReservedMin || p.Module > qid.ReservedMax {
		return 0, 0, false
	}
	return p.Module, p.Chapter, true
}

// remapLangKey re-keys one lang key (`chapter.<id>.<suffix>` and friends)
// through the remap; keys whose id is not in the remap are returned as-is.
func remapLangKey(key string, remap map[string]string) string {
	for _, prefix := range []string{"chapter_group.", "chapter.", "quest."} {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		rest := key[len(prefix):]
		dot := strings.Index(rest, ".")
		if dot < 0 {
			return key
		}
		id, suffix := rest[:dot], rest[dot+1:]
		if new, ok := remap[id]; ok {
			return prefix + new + "." + suffix
		}
		return key
	}
	return key
}
