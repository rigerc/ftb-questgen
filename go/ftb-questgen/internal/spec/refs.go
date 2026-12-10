package spec

// Item-reference collection: the set of item ids a spec names, in the
// order the validator walks the document. `spec check` (M7) resolves
// these against the pack's item manifest (unknown ids are WARN, §1.7 —
// a lang-key manifest is a proxy for the registry, not the registry).
//
// Icons are included: a typo'd chapter icon shows up as a barrier block
// in the sidebar exactly like a typo'd task item.

import "sort"

// ItemRefs returns every item id the spec names — task items, reward
// items, table-entry items, and the chapter/quest/table icons — sorted
// and de-duplicated. It is a pure function of the model.
func ItemRefs(sp *Spec) []string {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, t := range sp.Tables {
		collectTable(t, add)
	}
	for _, c := range sp.Chapters {
		add(c.Icon)
		for _, t := range c.Tables {
			collectTable(t, add)
		}
		for _, q := range c.Quests {
			add(q.Icon)
			for _, t := range q.Tasks {
				if id, _, ok := t.ItemOf(); ok {
					add(id)
				}
			}
			for _, r := range q.Rewards {
				if id, _, ok := r.ItemOfNamed("item"); ok {
					add(id)
				}
			}
			for _, t := range q.Tables {
				collectTable(t, add)
			}
		}
	}
	sort.Strings(ids)
	return ids
}

func collectTable(t *Table, add func(string)) {
	add(t.Icon)
	for _, r := range t.Rewards {
		if id, _, ok := r.ItemOfNamed("item"); ok {
			add(id)
		}
	}
}
