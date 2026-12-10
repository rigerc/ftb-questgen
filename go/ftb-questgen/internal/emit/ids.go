package emit

// Id assignment — the computed qid scheme of PLAN.md §8 Ids, mirrored from
// vendored FUQ tools/qid.py + skill/scripts/fuqids.py (whose allocation
// examples FUQ docs/MODULE-SPEC.md §4 pins):
//
//	chapter      qid(module, chapterNo, chapter, 0, 1)      — slot per chapter
//	chapter group qid(module, 0, chapter_group, 0, chapterNo) — module-wide (CC=00)
//	quest        qid(module, chapterNo, quest, ownerNo, 0)   — ownerNo = 1-based position
//	task         qid(module, chapterNo, task, ownerNo, taskIdx)   — taskIdx from 1
//	reward       qid(module, chapterNo, reward, ownerNo, rewardIdx) — rewardIdx from
//	                                                             REWARD_INDEX_BASE+1 = 11
//	reward table qid(module, 0, reward_table, 0, tableNo)    — module-wide (CC=00)
//	table entry  qid(module, 0, table_entry, tableNo, entryIdx) — owner = the table number
//
// A quest's `table_id` long is the table id's signed-long form (qid.ToLong).
// Table numbers follow the module-wide namespace order — spec-level tables
// first, then chapter-level blocks, then quest-level blocks, in document
// order, the same order spec.Validate builds the namespace in.
//
// Everything is a function of position: same spec ⇒ same ids, byte-identical
// output (AGENTS.md #5). Conservative renumbering (an id already correct for
// its slot is kept) is ChapterRemap in internal/qid — the M5 merge path;
// emit computes fresh ids and needs no remap.

import (
	"fmt"

	"ftb-questgen/internal/layout"
	"ftb-questgen/internal/qid"
	"ftb-questgen/internal/spec"
)

// buildIDs is one build's computed ids. Maps exist for lookup only; every
// iteration that shapes output walks the spec in document order.
type buildIDs struct {
	questIDs   map[string]string // spec quest id → hex id
	chapterIDs []string          // per chapter, document order
	groupIDs   []string
	placements [][]layout.Placement // per chapter, per quest, document order

	// objectIDs maps every task/reward/table-entry object to its computed
	// id; objectID reads from it. Keyed by pointer because objects have no
	// spec-level names — only looked up, never iterated.
	objectIDs map[*spec.Object]string

	// tableLong maps a table name to its id's signed long (the table_id
	// form quests reference).
	tableLong map[string]int64
}

func (ids *buildIDs) objectID(o *spec.Object) string {
	id, ok := ids.objectIDs[o]
	if !ok {
		// Every object of the build is assigned below; a miss is a bug,
		// not a book problem.
		return "0000000000000000"
	}
	return id
}

// assignIDs computes chapter, group, quest and child ids, and the
// coordinates from the layout oracle (§6.6).
func assignIDs(sp *spec.Spec, module int) (*buildIDs, error) {
	ids := &buildIDs{
		questIDs:  map[string]string{},
		objectIDs: map[*spec.Object]string{},
		tableLong: map[string]int64{},
	}

	for _, c := range sp.Chapters {
		chapterNo := c.Number
		chapterID, err := qid.QID(module, chapterNo, qid.KindChapter, 0, 1)
		if err != nil {
			return nil, err
		}
		groupID, err := qid.GroupID(module, chapterNo)
		if err != nil {
			return nil, err
		}
		ids.chapterIDs = append(ids.chapterIDs, chapterID)
		ids.groupIDs = append(ids.groupIDs, groupID)

		nodes := make([]layout.Node, 0, len(c.Quests))
		for qi, q := range c.Quests {
			owner := qi + 1
			questID, err := qid.QID(module, chapterNo, qid.KindQuest, owner, 0)
			if err != nil {
				return nil, err
			}
			ids.questIDs[q.ID] = questID
			for ti, t := range q.Tasks {
				id, err := qid.QID(module, chapterNo, qid.KindTask, owner, ti+1)
				if err != nil {
					return nil, err
				}
				ids.objectIDs[t] = id
			}
			for ri, r := range q.Rewards {
				id, err := qid.QID(module, chapterNo, qid.KindReward, owner, qid.RewardIndexBase+1+ri)
				if err != nil {
					return nil, err
				}
				ids.objectIDs[r] = id
			}
			// Layout nodes carry spec ids; external (cross-chapter)
			// dependencies create no tier of their own, as layout_fix
			// treats them.
			nodes = append(nodes, layout.Node{ID: q.ID, Size: questSize(q), Deps: append([]string(nil), q.Dependencies...)})
		}
		ids.placements = append(ids.placements, layout.Place(nodes, layout.DefaultSpacing))
	}
	return ids, nil
}

func questSize(q *spec.Quest) float64 {
	if q.SizeSet && q.Size > 0 {
		return q.Size
	}
	return 1
}

// builtTable is one authored table with its computed id.
type builtTable struct {
	spec     *spec.Table
	number   int    // 1-based, module-wide namespace order
	filename string // file stem
	hex      string
	long     int64

	ids *buildIDs // for entry id lookups in tableDoc
}

// tableSet is the module-wide table namespace of one build.
type tableSet struct {
	order  []*builtTable // document order
	byName map[string]*builtTable
}

// assignTables numbers and ids the authored tables. The namespace is
// module-wide (reward-table ids are CC=00): spec-level blocks first, then
// chapter-level blocks, then quest-level blocks, in document order — the
// same order spec.Validate assembles it in.
func assignTables(sp *spec.Spec, module int) (*tableSet, error) {
	set := &tableSet{byName: map[string]*builtTable{}}
	add := func(t *spec.Table) error {
		filename := t.Filename
		if filename == "" {
			filename = t.Name
		}
		number := len(set.order) + 1
		hex, err := qid.TableID(module, number)
		if err != nil {
			return err
		}
		long, err := qid.ToLong(hex)
		if err != nil {
			return err
		}
		bt := &builtTable{spec: t, number: number, filename: filename, hex: hex, long: long}
		set.order = append(set.order, bt)
		set.byName[t.Name] = bt
		return nil
	}
	for _, t := range sp.Tables {
		if err := add(t); err != nil {
			return nil, err
		}
	}
	for _, c := range sp.Chapters {
		for _, t := range c.Tables {
			if err := add(t); err != nil {
				return nil, err
			}
		}
		for _, q := range c.Quests {
			for _, t := range q.Tables {
				if err := add(t); err != nil {
					return nil, err
				}
			}
		}
	}
	return set, nil
}

// assignTableEntries gives every table entry its computed id (table_entry
// scheme, owner = the table number, index from 1) and wires the table longs
// into the id context the quest documents reference.
func assignTableEntries(tables *tableSet, ids *buildIDs, module int) error {
	for name, bt := range tables.byName {
		ids.tableLong[name] = bt.long
	}
	for _, bt := range tables.order {
		bt.ids = ids
		for i, e := range bt.spec.Rewards {
			id, err := qid.TableEntryID(module, bt.number, i+1)
			if err != nil {
				return fmt.Errorf("emit: table %s entry %d: %w", bt.spec.Name, i+1, err)
			}
			ids.objectIDs[e] = id
		}
	}
	return nil
}
