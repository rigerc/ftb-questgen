package spec

// Questlog validation (QUESTLOG-PLAN.md §6 Q2).
//
// Validate dispatches on the spec's target: the FTB path is the untouched
// validateFTB, and this file owns the structural rules decode cannot check
// for a Questlog spec. It deliberately does NOT re-implement the QL gates
// (QUESTLOG-PLAN §5): file/id casing and collisions (QL1), registry
// conformance via the JSON Schemas (QL2), reference resolution (QL3),
// manifest checks (QL4), the emitted-output cycle gate (QL5) and the
// sort_order/title warnings (QL8) are separate milestones. The spec-level
// graph resolution is the same cheap early rejection FTB already performs —
// a dangling spec-local dependency (or a cycle) is worth failing before any
// Questlog file is written.
//
// Warnings are separate from Validate so existing FTB callers keep treating
// every Validate result as fatal. The only Questlog warning is the
// deprecated `order` alias, which Questlog still honours beside sort_order
// but should not be emitted (skill/references/questlog-format.md).

import (
	"fmt"
	"strings"

	"ftb-questgen/internal/schema"
)

// Validate returns the spec's problems in document order; an empty slice
// means the spec is buildable.
func Validate(sp *Spec) []error {
	if sp.Target == schema.TargetQuestlog {
		return validateQuestlog(sp)
	}
	return validateFTB(sp)
}

// Warnings returns non-fatal findings. They are separate from Validate so a
// warning can never fail a spec; `spec check` prints them and exits 0.
func Warnings(sp *Spec) []string {
	if sp.Target != schema.TargetQuestlog {
		return nil
	}
	var ws []string
	for ci, c := range sp.Chapters {
		for qi, q := range c.Quests {
			if q.OrderSet {
				ws = append(ws, fmt.Sprintf(
					"chapters[%d].quests[%d]: field \"order\" is deprecated (Questlog honours it as a legacy sort_order alias); use sort_order",
					ci, qi))
			}
		}
	}
	return ws
}

func validateQuestlog(sp *Spec) []error {
	es := errors{}

	if len(sp.Chapters) == 0 {
		es = append(es, fmt.Errorf("chapters: a spec needs at least one chapter"))
	}

	stems := map[string]bool{}
	for i, c := range sp.Chapters {
		path := fmt.Sprintf("chapters[%d]", i)
		if !filenameRe.MatchString(c.Filename) {
			es = append(es, fmt.Errorf("%s: filename %q must match [a-z0-9][a-z0-9_-]*", path, c.Filename))
		}
		lower := strings.ToLower(c.Filename)
		if stems[lower] {
			es = append(es, fmt.Errorf("%s: filename %q is used twice (filenames must be unique case-insensitively)", path, c.Filename))
		}
		stems[lower] = true
		if strings.TrimSpace(c.Title) == "" && c.Title != "" {
			es = append(es, fmt.Errorf("%s: name is blank", path))
		}
		if c.Icon != "" && !validItemID(c.Icon) {
			es = append(es, itemIDError(path+".icon", c.Icon))
		}
		for j, q := range c.Quests {
			es = append(es, validateQuestlogQuest(path, j, q)...)
		}
	}

	// Quest ids are unique across the spec and dependencies resolve; the
	// same rule FTB applies (cross-chapter edges are fine — QL4 lowers them
	// to successor-side quest_complete requirements).
	es = append(es, resolveGraph(sp)...)
	return es
}

func validateQuestlogQuest(chapterPath string, i int, q *Quest) []error {
	path := fmt.Sprintf("%s.quests[%d]", chapterPath, i)
	var es []error

	if !questlogQuestIDRe.MatchString(q.ID) {
		es = append(es, fmt.Errorf("%s: quest id %q must match [a-z0-9][a-z0-9_./-]* (Questlog ids are file paths)", path, q.ID))
	} else if !questlogPathSegmentsSafe(q.ID) {
		es = append(es, fmt.Errorf("%s: quest id %q is not a safe relative path", path, q.ID))
	}
	if strings.TrimSpace(q.Title) == "" && q.Title != "" {
		es = append(es, fmt.Errorf("%s: title is blank", path))
	}
	if q.Icon != "" && !validItemID(q.Icon) {
		es = append(es, itemIDError(path+".icon", q.Icon))
	}

	// A Questlog quest may legitimately have no objectives (it completes
	// immediately, or an unobtainable objective marks external completion),
	// so unlike FTB there is no "at least one task" rule here.
	for _, d := range q.Dependencies {
		if d == q.ID {
			es = append(es, fmt.Errorf("%s: quest depends on itself", path))
		}
	}
	return es
}
