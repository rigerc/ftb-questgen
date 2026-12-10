package qid

// Conservative renumbering — the Go port of fuqids.py::chapter_remap
// (FUQ import_chapter.py's rule, PLAN.md §8): every id in one chapter tree is
// recomputed from where the object sits, and an id that is ALREADY correct
// for its module/chapter/slot is kept. That is what makes a re-merge of the
// same donor, or growing a chapter, renumber only what moved — player
// progress, keyed on quest ids and `quest.<id>.*` lang keys, survives.
//
// Owner numbers are an allocation order, not document order: a quest that
// already carries its correct id keeps its number, and the unnumbered quests
// take the free numbers around it, in document order. The same conservative
// rule applies to tasks (indexes from 1) and rewards (indexes from
// RewardIndexBase+1 = 11).
//
// The mapping is exposed (old → new) so internal/merge (M5) can reuse it;
// internal/emit computes fresh ids directly from position and does not need
// it. This is library-level behavior, not emitter-level: emit writes nothing
// that carries a foreign id.

import (
	"fmt"
	"sort"

	"ftb-questgen/internal/snbt"
)

// ChapterRemap computes every id in one chapter document from its position,
// returning an old→new map to apply with RemapTree. Identity entries are
// included for ids that were already correct (applying those is a no-op),
// mirroring fuqids.py::chapter_remap(data, module, chapter_no): module and
// chapterNo are the slots the donor chapter is being placed into.
//
// It errors when the donor uses one id in two different slots — a malformed
// donor would otherwise renumber silently and corrupt whatever the second
// slot's references pointed at (the Python reference exits; the same
// condition becomes an error here).
//
// Objects without ids get no entry (the caller writes the computed id
// itself), but they still consume owner/index numbers — the numbering is an
// allocation order over the document's objects, not over its id-carrying
// subset.
func ChapterRemap(doc *snbt.Compound, module, chapterNo int) (map[string]string, error) {
	remap := map[string]string{}
	taken := map[string]bool{}

	alloc := func(old, new, slot string) error {
		if taken[new] && old != new {
			return fmt.Errorf("qid: computed id %s (%s) is taken — module/chapter assignment collides with itself", new, slot)
		}
		taken[new] = true
		if old == new {
			remap[old] = old // already correct for this position
			return nil
		}
		if prev, seen := remap[old]; seen && prev != new {
			return fmt.Errorf("qid: id %s used in two slots (%q then %q for %s) — donor is malformed", old, prev, new, slot)
		}
		remap[old] = new
		return nil
	}

	chapterOld := text(doc, "id")
	if chapterOld != "" && IsValidID(chapterOld) {
		newID, err := QID(module, chapterNo, KindChapter, 0, 1)
		if err != nil {
			return nil, err
		}
		if err := alloc(chapterOld, newID, "chapter"); err != nil {
			return nil, err
		}
	}

	groupOld := text(doc, "group")
	if groupOld != "" && IsValidID(groupOld) {
		newID, err := GroupID(module, chapterNo)
		if err != nil {
			return nil, err
		}
		if err := alloc(groupOld, newID, "chapter_group"); err != nil {
			return nil, err
		}
	}

	quests := compounds(doc, "quests")

	// Owner numbers: keep the number of every quest already carrying its
	// correct id, then hand out the free numbers in document order.
	ownerOf := make([]int, len(quests))
	used := map[int]bool{}
	for i, q := range quests {
		parts, ok := owned(text(q, "id"), module, chapterNo, KindQuest)
		if ok && parts.Owner != 0 && !used[parts.Owner] {
			ownerOf[i] = parts.Owner
			used[parts.Owner] = true
		}
	}
	nxt := 1
	for i := range quests {
		if ownerOf[i] == 0 {
			for used[nxt] {
				nxt++
			}
			ownerOf[i] = nxt
			used[nxt] = true
		}
	}

	for i, q := range quests {
		owner := ownerOf[i]
		if old := text(q, "id"); old != "" {
			newID, err := QID(module, chapterNo, KindQuest, owner, 0)
			if err != nil {
				return nil, err
			}
			if err := alloc(old, newID, "quest"); err != nil {
				return nil, err
			}
		}
		for _, child := range []struct {
			kind string
			key  string
			base int
		}{
			{KindTask, "tasks", 0},
			{KindReward, "rewards", RewardIndexBase},
		} {
			children := compounds(q, child.key)
			keep := make([]int, len(children)) // index per position; 0 = allocate
			childUsed := map[int]bool{}
			for pos, c := range children {
				parts, ok := owned(text(c, "id"), module, chapterNo, child.kind)
				if ok && parts.Owner == owner && !childUsed[parts.Index] {
					keep[pos] = parts.Index
					childUsed[parts.Index] = true
				}
			}
			childNxt := child.base + 1
			for pos, c := range children {
				index := keep[pos]
				if index == 0 {
					for childUsed[childNxt] {
						childNxt++
					}
					index = childNxt
					childUsed[index] = true
				}
				if old := text(c, "id"); old != "" {
					newID, err := QID(module, chapterNo, child.kind, owner, index)
					if err != nil {
						return nil, err
					}
					slot := fmt.Sprintf("%s of quest %d", child.kind, owner)
					if err := alloc(old, newID, slot); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	return remap, nil
}

// RemapTree substitutes every id string in the document (fuqids.py
// remap_tree): any string scalar anywhere in the tree whose decoded text is a
// key of the remap is replaced. Field and item order are preserved and the
// document's own trivia is untouched, so the substitution is a pure value
// edit — re-emitting a remapped parsed chapter is byte-identical except for
// the ids themselves.
func RemapTree(doc *snbt.Compound, remap map[string]string) {
	if len(remap) == 0 {
		return
	}
	remapValue(doc, remap)
}

func remapValue(v snbt.Value, remap map[string]string) {
	switch x := v.(type) {
	case *snbt.Compound:
		for i := range x.Fields {
			f := &x.Fields[i]
			if s, ok := f.Value.(*snbt.Scalar); ok && s.Kind == snbt.KindString {
				if newID, hit := remap[s.Text()]; hit {
					sc := snbt.NewString(newID)
					f.Value = &sc
					continue
				}
			}
			remapValue(f.Value, remap)
		}
	case *snbt.List:
		for i := range x.Items {
			it := &x.Items[i]
			if s, ok := it.Value.(*snbt.Scalar); ok && s.Kind == snbt.KindString {
				if newID, hit := remap[s.Text()]; hit {
					sc := snbt.NewString(newID)
					it.Value = &sc
					continue
				}
			}
			remapValue(it.Value, remap)
		}
	}
}

// owned parses value if it is already this library's id for the given slot
// (fuqids._owned).
func owned(value string, module, chapter int, kind string) (Parts, bool) {
	if !IsLibraryID(value) {
		return Parts{}, false
	}
	parts, err := Parse(value)
	if err != nil {
		return Parts{}, false
	}
	if parts.Module != module || parts.Chapter != chapter || parts.Type != kind {
		return Parts{}, false
	}
	return parts, true
}

func text(doc *snbt.Compound, key string) string {
	v, ok := doc.Get(key)
	if !ok {
		return ""
	}
	s, ok := v.(*snbt.Scalar)
	if !ok || s.Kind != snbt.KindString {
		return ""
	}
	return s.Text()
}

func compounds(doc *snbt.Compound, key string) []*snbt.Compound {
	v, ok := doc.Get(key)
	if !ok {
		return nil
	}
	list, ok := v.(*snbt.List)
	if !ok {
		return nil
	}
	var out []*snbt.Compound
	for i := range list.Items {
		if c, ok := list.Items[i].Value.(*snbt.Compound); ok {
			out = append(out, c)
		}
	}
	return out
}

// sortedRemap renders a remap deterministically for tests and reports.
func sortedRemap(remap map[string]string) [][2]string {
	keys := make([]string, 0, len(remap))
	for k := range remap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([][2]string, len(keys))
	for i, k := range keys {
		out[i] = [2]string{k, remap[k]}
	}
	return out
}
