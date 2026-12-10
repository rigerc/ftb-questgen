package merge

// Reward tables are files too (§6.13), and a merge is TABLE-AWARE (rewards
// epic ftb-ques-4vq.4, the M5 row):
//
//   - every reward table a SELECTED donor chapter references (its
//     `table_id` long) must resolve in the merged book: a donor table whose
//     id already exists in the target REUSES the target's file when the
//     parsed content matches and HARD-ERRORS when it differs — tables are
//     never silently re-id'd and never overwritten; a table the target
//     lacks is COPIED in with its donor id (id-preserving copy — its
//     `table_id` refs in the merged chapters point at exactly that id);
//   - donor tables referenced by NO selected chapter are DROPPED and
//     reported (a merge copies what the merged chapters need, not the
//     donor's whole library);
//   - a donor table whose FILENAME exists in the target with a different id
//     is a hard error too (the copy would overwrite the target's file).
//
// Ids are uids: table ids are never restamped (§6.13), and a `table_id`
// long is an unquoted decimal scalar the tree remap cannot touch, so
// references survive both id paths unchanged.
//
// Content comparison is semantic: both files through the canonical writer —
// key order and whitespace trivia are not content. Byte identity is NOT
// required for reuse; parsed-content identity is.

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/qid"
	"ftb-questgen/internal/snbt"
)

// tableDecision is one donor table's disposition.
type tableDecision struct {
	Hex       string // the table id, as written (upper-case hex)
	DonorFile string // donor file stem, e.g. "common_crate"
	HostFile  string // for Reuse: the target file that was kept
}

// tablePlan sorts the decisions into the three dispositions.
type tablePlan struct {
	Copy  []tableDecision // copied into the merged book (id-preserving)
	Reuse []tableDecision // target's twin kept (same id, same content)
	Drop  []tableDecision // referenced by no selected chapter
}

// referencedTables maps every `table_id` long of the transformed donor
// chapters to the donor table file that owns it — or "" when the reference
// is target-only (the donor's own R8 fires on target-only refs; the merge
// resolves refs against donor ∪ target, which is what the merge guarantees).
func referencedTables(ts []*transformedChapter, donor *book.Book, target *book.Book) (map[string]string, error) {
	// donor table id (as written) -> donor file stem
	byID := map[string]string{}
	for _, t := range donor.Tables {
		id := t.ID()
		if id == "" {
			continue // the "-" / "#" no-id forms; the lint already flagged it
		}
		if prev, seen := byID[id]; seen {
			return nil, fmt.Errorf("merge: donor table id %s appears in %s and %s — the donor is malformed", id, prev, t.Filename)
		}
		byID[id] = strings.TrimSuffix(t.Filename, ".snbt")
	}
	longByID := map[int64]string{}
	for hex, stem := range byID {
		long, err := qid.ToLong(hex)
		if err != nil {
			return nil, fmt.Errorf("merge: donor table %s: %w", stem, err)
		}
		longByID[long] = hex
	}
	// The target's table longs: refs that resolve there need no copy.
	hostLongs := map[int64]bool{}
	for _, t := range target.Tables {
		if hex := t.ID(); hex != "" {
			long, err := qid.ToLong(hex)
			if err == nil {
				hostLongs[long] = true
			}
		}
	}

	// Every table_id long in the transformed trees.
	refs := map[string]bool{} // hex id -> referenced
	for _, t := range ts {
		for _, raw := range tableIDLongs(t.Doc) {
			hex, ok := longByID[raw]
			if !ok {
				if hostLongs[raw] {
					continue // the target already has this table
				}
				return nil, fmt.Errorf("merge: donor chapter references table long %d that neither the donor nor the target carries — merge it with the table, or strip the reward", raw)
			}
			refs[hex] = true
		}
	}
	out := map[string]string{}
	for hex := range refs {
		out[hex] = byID[hex]
	}
	return out, nil
}

// tableIDLongs walks a chapter tree and returns every `table_id` field's
// long value (the game's numeric reference form, `table_id: 2492…L`).
func tableIDLongs(v snbt.Value) []int64 {
	var out []int64
	switch x := v.(type) {
	case *snbt.Compound:
		if f, ok := x.Get("table_id"); ok {
			if s, ok := f.(*snbt.Scalar); ok {
				if n, err := s.Int64(); err == nil {
					out = append(out, n)
				}
			}
		}
		for i := range x.Fields {
			out = append(out, tableIDLongs(x.Fields[i].Value)...)
		}
	case *snbt.List:
		for i := range x.Items {
			out = append(out, tableIDLongs(x.Items[i].Value)...)
		}
	}
	return out
}

// planTables makes the copy/reuse/drop decisions, refusing on collisions.
func planTables(ts []*transformedChapter, target *book.Book, donor *book.Book) (*tablePlan, error) {
	refs, err := referencedTables(ts, donor, target)
	if err != nil {
		return nil, err
	}

	// target table id -> file stem
	hostByID := map[string]string{}
	hostByStem := map[string]string{}
	for _, t := range target.Tables {
		id := t.ID()
		stem := strings.TrimSuffix(t.Filename, ".snbt")
		if id != "" {
			hostByID[id] = stem
		}
		hostByStem[stem] = id
	}

	plan := &tablePlan{}
	var hexes []string
	for hex := range refs {
		hexes = append(hexes, hex)
	}
	sort.Strings(hexes)

	for _, hex := range hexes {
		donorStem := refs[hex]
		hostStem, inHost := hostByID[hex]
		switch {
		case !inHost:
			if other, taken := hostByStem[donorStem]; taken && other != hex {
				return nil, fmt.Errorf("merge: donor table %s (id %s) collides with the target's reward_tables/%s.snbt (id %s) — the copy would overwrite it; rename one file", donorStem, hex, donorStem, other)
			}
			plan.Copy = append(plan.Copy, tableDecision{Hex: hex, DonorFile: donorStem})
		default:
			// Same id on both sides: reuse when the parsed content matches,
			// hard error when it differs — never silently re-id or overwrite.
			donorDoc := donorTableDoc(donor, donorStem)
			hostDoc := hostTableDoc(target, hostStem)
			if bytes.Equal(canonical(donorDoc), canonical(hostDoc)) {
				plan.Reuse = append(plan.Reuse, tableDecision{Hex: hex, DonorFile: donorStem, HostFile: hostStem})
			} else {
				return nil, fmt.Errorf("merge: donor table %s and target reward_tables/%s.snbt share id %s but differ in content — a merge never re-ids or overwrites a table; reconcile the two files first", donorStem, hostStem, hex)
			}
		}
	}

	// Unreferenced donor tables: dropped and reported.
	var dropped []string
	for _, t := range donor.Tables {
		id := t.ID()
		_, referenced := refs[id]
		if id == "" || referenced {
			continue
		}
		dropped = append(dropped, strings.TrimSuffix(t.Filename, ".snbt"))
	}
	sort.Strings(dropped)
	for _, stem := range dropped {
		plan.Drop = append(plan.Drop, tableDecision{DonorFile: stem})
	}
	return plan, nil
}

func donorTableDoc(donor *book.Book, stem string) *snbt.Compound {
	for _, t := range donor.Tables {
		if strings.TrimSuffix(t.Filename, ".snbt") == stem {
			return t.Doc()
		}
	}
	return nil
}

func hostTableDoc(target *book.Book, stem string) *snbt.Compound {
	for _, t := range target.Tables {
		if strings.TrimSuffix(t.Filename, ".snbt") == stem {
			return t.Doc()
		}
	}
	return nil
}

// canonical renders a document through the canonical writer — the semantic
// content of a table, independent of key order and whitespace trivia.
func canonical(doc *snbt.Compound) []byte {
	if doc == nil {
		return nil
	}
	return snbt.Dump(doc)
}
