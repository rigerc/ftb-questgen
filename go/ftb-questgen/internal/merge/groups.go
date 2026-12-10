package merge

// Chapter groups: reuse by title (an existing group with the same title is
// reused, not duplicated), join by id (the donor gid already exists in the
// target), or add. Mirrors merge_book.py::run_merge's group block, with two
// deliberate extensions:
//
//   - group titles also come from the chapter_groups.snbt `title` fields
//     (inline-style books keep titles there — §6.3), not only from lang;
//   - an added group carries the donor group's document (id, title,
//     order_index), not a bare { id: … } — an inline-style target would
//     otherwise gain an unnamed group.

import (
	"fmt"
	"sort"
	"strings"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/snbt"
)

// groupPlan is the group decision, made before anything is written.
type groupPlan struct {
	// Reused maps donor gid -> target gid (reuse by title), in donor
	// chapter order.
	Reused [][2]string
	// Add are the new entries for chapter_groups.snbt (donor group docs
	// after the tree remap — their ids are final), in donor chapter order.
	Add []*snbt.Compound
	// AddIDs are the ids of Add, for the result.
	AddIDs []string
	// GroupsDoc is the target's chapter_groups document (nil → created).
	GroupsDoc *snbt.Compound
	// Joined marks donor gids that resolved to an existing target group
	// (by title or by id) — their lang keys and docs are not added.
	Joined map[string]bool
}

// planGroups resolves the donor chapters' group fields against the target.
// It reads the FINAL (post-remap) group ids.
func planGroups(ts []*transformedChapter, target *book.Book, donor *book.Book, warn func(string)) (*groupPlan, error) {
	plan := &groupPlan{Joined: map[string]bool{}}

	// --- the target's groups: ids, and titles (lang + inline) --------------
	hostGroups := map[string]bool{}
	for _, g := range target.Groups {
		if id := g.ID(); id != "" {
			hostGroups[id] = true
		}
	}
	hostTitles := map[string]string{} // normalized title -> gid
	for _, g := range target.Groups {
		if id := g.ID(); id == "" {
			continue
		}
		if t := scalarText(g.Doc(), "title"); t != "" {
			addTitle(hostTitles, t, g.ID())
		}
	}
	for _, lf := range target.Lang {
		for _, e := range lf.Entries() {
			gid, ok := langGroupID(e.Key)
			if !ok {
				continue
			}
			if s, ok := e.Value.(*snbt.Scalar); ok && s.Kind == snbt.KindString && s.Text() != "" {
				addTitle(hostTitles, s.Text(), gid)
			}
		}
	}

	// --- the donor's group titles (lang + inline group docs) ---------------
	donorTitles := map[string]string{}
	for _, g := range donor.Groups {
		if id := g.ID(); id != "" {
			if t := scalarText(g.Doc(), "title"); t != "" {
				donorTitles[id] = t
			}
		}
	}
	for _, lf := range donor.Lang {
		for _, e := range lf.Entries() {
			gid, ok := langGroupID(e.Key)
			if !ok {
				continue
			}
			if s, ok := e.Value.(*snbt.Scalar); ok && s.Kind == snbt.KindString && s.Text() != "" {
				if _, seen := donorTitles[gid]; !seen {
					donorTitles[gid] = s.Text()
				}
			}
		}
	}

	// --- the target's groups document (touched only when groups are added) --
	if doc := target.GroupsDoc(); doc != nil {
		plan.GroupsDoc = doc
	} else {
		doc := &snbt.Compound{}
		list := &snbt.List{}
		setField(doc, "chapter_groups", list)
		plan.GroupsDoc = doc
	}

	// --- resolve each selected chapter's group ------------------------------
	resolved := map[string]string{} // donor gid -> final gid
	var order []string              // donor gids in first-seen order
	for _, t := range ts {
		gid, ok := chapterGroupField(t.Doc)
		if !ok {
			continue // a chapter without a group stays without one
		}
		if _, seen := resolved[gid]; seen {
			continue
		}
		order = append(order, gid)
		title := donorTitles[gid]
		var reused string
		if title != "" {
			reused = hostTitles[normalizeTitle(title)]
		}
		switch {
		case reused != "":
			resolved[gid] = reused
			plan.Reused = append(plan.Reused, [2]string{gid, reused})
			plan.Joined[gid] = true
			warn(fmt.Sprintf("reusing existing group %s for %s (%s)", reused, gid, title))
		case hostGroups[gid]:
			resolved[gid] = gid
			plan.Joined[gid] = true
		default:
			resolved[gid] = gid // added as-is
		}
	}

	// --- apply the resolution to every chapter ------------------------------
	for _, t := range ts {
		gid, ok := chapterGroupField(t.Doc)
		if !ok {
			continue
		}
		final := resolved[gid]
		if final == "" {
			final = gid
		}
		setStringField(t.Doc, "group", final)
	}

	// --- entries to add (donor group docs whose id survived) ----------------
	for _, gid := range order {
		if plan.Joined[gid] {
			continue
		}
		entry := donorGroupDoc(donor, gid)
		if entry == nil {
			entry = &snbt.Compound{}
			setStringField(entry, "id", gid)
		}
		plan.Add = append(plan.Add, entry)
		plan.AddIDs = append(plan.AddIDs, gid)
	}
	return plan, nil
}

// donorGroupDoc finds the donor's chapter_groups entry for a FINAL group id.
// transformChapters remapped the donor group docs in place, so their ids are
// final here; a missing entry (donor has no chapter_groups.snbt) is built by
// the caller.
func donorGroupDoc(donor *book.Book, gid string) *snbt.Compound {
	for _, g := range donor.Groups {
		if g.ID() == gid {
			return g.Doc()
		}
	}
	return nil
}

// setGroupsList appends entries to the chapter_groups list of a groups
// document, creating the list when the doc has none.
func setGroupsList(doc *snbt.Compound, entries []*snbt.Compound) {
	list, ok := doc.Get("chapter_groups")
	if !ok {
		l := &snbt.List{}
		list = l
		setField(doc, "chapter_groups", l)
	}
	lst := list.(*snbt.List)
	for _, e := range entries {
		lst.Items = append(lst.Items, snbt.Item{Value: e})
	}
}

// langGroupID extracts the group id of a `chapter_group.<id>.<suffix>` key.
func langGroupID(key string) (string, bool) {
	const prefix = "chapter_group."
	if !strings.HasPrefix(key, prefix) {
		return "", false
	}
	rest := key[len(prefix):]
	dot := strings.Index(rest, ".")
	if dot < 0 {
		return "", false
	}
	id := rest[:dot]
	if id == "" {
		return "", false
	}
	return id, true
}

// normalizeTitle is the oracle's norm_title: lowercase, [a-z0-9] only.
func normalizeTitle(t string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(t) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func addTitle(m map[string]string, title, gid string) {
	norm := normalizeTitle(title)
	if norm == "" {
		return
	}
	if _, seen := m[norm]; !seen {
		m[norm] = gid
	}
}

// verifyGroupWiring reloads the merged book's chapter_groups.snbt and
// confirms every merged chapter's group is actually there (the oracle's
// "chapter group(s) still missing after merge" check).
func verifyGroupWiring(out *book.Book, ts []*transformedChapter) error {
	present := map[string]bool{}
	for _, g := range out.Groups {
		if id := g.ID(); id != "" {
			present[id] = true
		}
	}
	var missing []string
	for _, t := range ts {
		gid, ok := chapterGroupField(t.Doc)
		if !ok || gid == "0000000000000000" {
			continue
		}
		if !present[gid] {
			missing = append(missing, gid)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("merge: chapter group(s) still missing after merge: %s", strings.Join(missing, " "))
	}
	return nil
}
