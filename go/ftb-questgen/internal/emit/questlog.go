package emit

// Questlog emission (QUESTLOG-PLAN.md §6 Q3/Q4).
//
// One spec becomes a staging tree the game loads directly:
//
//	<out>/chapters/<chapter-stem>.json
//	<out>/quests/<chapter-stem>/<quest-id>.json
//
// The quest file IS the id: `quests/create/cogwheels.json` is
// `questlog:create/cogwheels` (QUESTLOG-PLAN §3). There are no id fields and
// no signed-long ids — internal/qid is deliberately not used here.
//
// Dependencies (QL4) are lowered to successor-side requirements:
//
//	dependencies: ["cogwheels"]  ->  requirements: [
//	  {"type": "questlog:quest_complete", "quest": "questlog:create/cogwheels"}
//	]
//
// Scope decision: same-chapter-only dependencies are NOT enforced for the
// questlog target. Questlog's layout puts each chapter in its own directory,
// but a quest_complete requirement carries a full resource location, so a
// cross-chapter edge is expressible and the loader resolves it. QL2's
// validateQuestlog already accepts cross-chapter spec dependencies (it reuses
// the FTB graph rule), so QL4 lowers them with the target quest's own chapter
// stem instead of pretending the edge does not exist.
//
// Everything is new content written through fsutil's atomic temp+rename
// (AGENTS.md #4); a non-empty --out is refused like the FTB build. The whole
// tree is rendered in memory first, so a validation, cycle or collision error
// leaves no partial staging directory behind.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"ftb-questgen/internal/fsutil"
	"ftb-questgen/internal/progression"
	"ftb-questgen/internal/schema"
	"ftb-questgen/internal/spec"
)

// QuestlogOptions are the Questlog build's knobs. There is no module, style
// or locale: those are FTB emission concepts with no Questlog meaning.
type QuestlogOptions struct {
	Dir string // staging directory to write; must be new or empty
}

// BuildQuestlog writes the Questlog staging tree for sp and returns the
// result. A cycle, a dangling dependency or a case-insensitive filename
// collision is a hard error naming what is wrong.
func BuildQuestlog(sp *spec.Spec, opts QuestlogOptions) (Result, error) {
	res := Result{Dir: opts.Dir}
	if sp == nil {
		return res, fmt.Errorf("emit: nil spec")
	}
	if sp.Target != schema.TargetQuestlog {
		return res, fmt.Errorf("emit: questlog build needs a questlog-target spec (got %q)", sp.Target)
	}
	if opts.Dir == "" {
		return res, fmt.Errorf("emit: no output directory")
	}

	// QL4 runs before Validate so a cycle or a dangling dependency names the
	// quests involved (full Questlog ids) rather than only a document path.
	graph, err := progression.FromSpec(sp)
	if err != nil {
		return res, fmt.Errorf("emit: %w", err)
	}
	if !graph.Acyclic() {
		return res, fmt.Errorf("emit: quest dependency cycle: %s",
			strings.Join(progression.FormatCycles(graph.Cycles), "; "))
	}

	if errs := spec.Validate(sp); len(errs) > 0 {
		return res, fmt.Errorf("emit: spec is not valid:\n%s", joinErrors(errs))
	}

	files, err := questlogDocs(sp, graph)
	if err != nil {
		return res, err
	}

	// Case-insensitive collisions are a HARD error (AGENTS.md #4): on macOS
	// and Windows quests/create/Wheels.json and quests/create/wheels.json
	// merge into one file and the game silently loses one quest. Full
	// relative paths are compared, so a directory differing only in case is
	// caught too.
	rels := make([]string, len(files))
	for i, f := range files {
		rels[i] = filepath.ToSlash(f.rel)
	}
	if err := checkQuestlogCollisions(rels); err != nil {
		return res, fmt.Errorf("emit: %w", err)
	}

	if err := prepareOut(opts.Dir); err != nil {
		return res, err
	}

	written := make([]string, 0, len(files))
	for _, f := range files {
		path := filepath.Join(opts.Dir, f.rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return res, fmt.Errorf("emit: %w", err)
		}
		if err := fsutil.WriteFileAtomic(path, f.data, 0o644); err != nil {
			return res, fmt.Errorf("emit: write %s: %w", path, err)
		}
		written = append(written, f.rel)
	}
	sort.Strings(written)

	res.Files = written
	res.Chapters = len(sp.Chapters)
	res.Quests = countQuests(sp)
	return res, nil
}

// questlogDoc is one rendered file: a relative path plus its canonical bytes.
type questlogDoc struct {
	rel  string
	data []byte
}

// checkQuestlogCollisions is the QL3 hard-error seam: the whole write plan is
// checked case-insensitively before anything reaches disk. Spec validation
// already keeps ids lowercase, but the emitter must not rely on that (a
// future decoder loosening, or a programmatically built spec, could present
// colliding names).
func checkQuestlogCollisions(rels []string) error {
	return fsutil.CheckCaseCollisions(rels)
}

// questlogDocs renders the whole tree in document order. The order is not
// semantic (files are independent), but it keeps error attribution and the
// result's file list deterministic.
func questlogDocs(sp *spec.Spec, graph *progression.Graph) ([]questlogDoc, error) {
	var docs []questlogDoc

	numbers := make([]int, len(sp.Chapters))
	anyDefault := false
	for i, c := range sp.Chapters {
		numbers[i] = i + 1 // implicit chapter order = document position (1-based)
		if c.NumberSet {
			numbers[i] = c.Number
		}
		if c.DefaultChapterSet {
			anyDefault = true
		}
	}

	for ci, c := range sp.Chapters {
		doc := chapterJSON(c, numbers[ci], !anyDefault && ci == 0)
		data, err := encodeJSON(doc)
		if err != nil {
			return nil, fmt.Errorf("emit: chapter %q: %w", c.Filename, err)
		}
		docs = append(docs, questlogDoc{
			rel:  filepath.Join("chapters", c.Filename+".json"),
			data: data,
		})
	}

	for ci, c := range sp.Chapters {
		for qi, q := range c.Quests {
			doc, err := questJSON(c, numbers[ci], qi, q, graph)
			if err != nil {
				return nil, fmt.Errorf("emit: quest %q: %w", q.ID, err)
			}
			data, err := encodeJSON(doc)
			if err != nil {
				return nil, fmt.Errorf("emit: quest %q: %w", q.ID, err)
			}
			// The quest id is a path: a spec-local id may carry `/`, creating
			// nested directories under the chapter directory.
			docs = append(docs, questlogDoc{
				rel:  filepath.Join("quests", c.Filename, filepath.FromSlash(q.ID)+".json"),
				data: data,
			})
		}
	}
	return docs, nil
}

// chapterJSON writes one chapter file in the reference document's field
// order (name, translatable, icon, order, default_chapter, hidden,
// hide_when_empty). `order` is the spec chapter Number, or the 1-based
// document position when the spec leaves it implicit.
func chapterJSON(c *spec.Chapter, order int, defaultChapter bool) *jsonObject {
	doc := newJSONObject()
	if c.Title != "" {
		doc.setString("name", c.Title)
	}
	if c.TranslatableSet {
		doc.setBool("translatable", c.Translatable)
	}
	if c.Icon != "" {
		doc.set("icon", renderableItem(c.Icon))
	}
	doc.setInt("order", int64(order))
	switch {
	case c.DefaultChapterSet:
		doc.setBool("default_chapter", c.DefaultChapter)
	case defaultChapter:
		// The plan's default: the first chapter is the main chapter when the
		// spec names none (Questlog sorts questlog:main first).
		doc.setBool("default_chapter", true)
	}
	if c.HiddenSet {
		doc.setBool("hidden", c.Hidden)
	}
	if c.HideWhenEmptySet {
		doc.setBool("hide_when_empty", c.HideWhenEmpty)
	}
	return doc
}

// questJSON writes one quest file in the reference document's field order.
func questJSON(c *spec.Chapter, chapterOrder, position int, q *spec.Quest, graph *progression.Graph) (*jsonObject, error) {
	doc := newJSONObject()
	doc.setString("title", questlogTitle(q))
	if len(q.Description) > 0 {
		lines := make(jsonArray, 0, len(q.Description))
		for _, line := range q.Description {
			lines = append(lines, jsonString(line))
		}
		doc.set("description", lines)
	}

	// QL4: dependencies become successor-side requirements. The graph
	// carries the full-id targets (cross-chapter included).
	full := progression.QuestID(c.Filename, q.ID)
	if reqs := graph.Deps[full]; len(reqs) > 0 {
		requirements := make(jsonArray, 0, len(reqs))
		for _, dep := range reqs {
			requirements = append(requirements, questCompleteRequirement(dep))
		}
		doc.set("requirements", requirements)
	}

	if len(q.Objectives) > 0 {
		objectives := make(jsonArray, 0, len(q.Objectives))
		for _, o := range q.Objectives {
			obj, err := objectJSON(o)
			if err != nil {
				return nil, err
			}
			objectives = append(objectives, obj)
		}
		doc.set("objectives", objectives)
	}
	if len(q.Rewards) > 0 {
		rewards := make(jsonArray, 0, len(q.Rewards))
		for _, r := range q.Rewards {
			obj, err := objectJSON(r)
			if err != nil {
				return nil, err
			}
			rewards = append(rewards, obj)
		}
		doc.set("rewards", rewards)
	}

	// Authored sort_order wins; the deprecated `order` alias is honoured
	// when authored (Questlog still reads it) but never re-emitted under its
	// old name. Otherwise chapter Number × 1000 + 0-based document position,
	// the §3 spacing that leaves room for hand-authored inserts.
	doc.setInt("sort_order", int64(questlogSortOrder(chapterOrder, position, q)))
	if q.Icon != "" {
		doc.set("icon", renderableItem(q.Icon))
	}
	doc.setString("chapter", progression.ChapterID(c.Filename))
	if q.IncludeInMainSet {
		doc.setBool("include_in_main", q.IncludeInMain)
	}
	if q.HiddenSet {
		doc.setBool("hidden", q.Hidden)
	}
	if q.HideWhenCompletedSet {
		doc.setBool("hide_when_completed", q.HideWhenCompleted)
	}
	if q.RepeatableSet {
		doc.setBool("repeatable", q.Repeatable)
	}
	if q.GlobalSet {
		doc.setBool("global", q.Global)
	}
	if q.ToastOnUnlockSet {
		doc.setBool("toast_on_unlock", q.ToastOnUnlock)
	}
	if q.ToastOnCompleteSet {
		doc.setBool("toast_on_complete", q.ToastOnComplete)
	}
	if q.ShowPopupOnUnlockSet {
		doc.setBool("show_popup_on_unlock", q.ShowPopupOnUnlock)
	}
	return doc, nil
}

// questCompleteRequirement is the one requirement object a lowered
// dependency produces.
func questCompleteRequirement(questID string) *jsonObject {
	req := newJSONObject()
	req.setString("type", "questlog:quest_complete")
	req.setString("quest", questID)
	return req
}

// objectJSON writes one objective/reward object: `type` first, then the
// registry's field list order (base display fields, then the type's own), so
// the key order is a pure function of the registry and the authored field
// set. Nested raw values keep their authored order (jsonw).
func objectJSON(o *spec.Object) (*jsonObject, error) {
	doc := newJSONObject()
	doc.setString("type", o.Type)

	ordered := make([]string, 0, len(o.Fields))
	seen := make(map[string]bool, len(o.Fields))
	if ty, ok := schema.LookupFor(schema.TargetQuestlog, o.Kind, o.Type); ok {
		for _, f := range ty.Fields {
			if _, present := o.Field(f.Name); present {
				ordered = append(ordered, f.Name)
				seen[f.Name] = true
			}
		}
	}
	var extra []string
	for _, f := range o.Fields {
		if !seen[f.Name] {
			extra = append(extra, f.Name)
		}
	}
	sort.Strings(extra) // remain deterministic if a field ever leaves the registry
	ordered = append(ordered, extra...)

	for _, name := range ordered {
		f, _ := o.Field(name)
		v, err := fieldJSONValue(f.Value)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", name, err)
		}
		doc.set(name, v)
	}
	return doc, nil
}

// fieldJSONValue converts one decoded spec value to its JSON form. The
// Questlog registry only uses plain JSON scalars and JSON-valued shapes; the
// FTB-specific Item/Triple cases are kept for completeness.
func fieldJSONValue(v spec.Value) (jsonValue, error) {
	switch v := v.(type) {
	case spec.String:
		return jsonString(v), nil
	case spec.Int:
		return jsonNumber(strconv.FormatInt(int64(v), 10)), nil
	case spec.Float:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("non-finite number")
		}
		return jsonNumber(strconv.FormatFloat(f, 'g', -1, 64)), nil
	case spec.Bool:
		return jsonBool(v), nil
	case spec.RawJSON:
		parsed, err := parseJSONValue(v.Raw)
		if err != nil {
			return nil, err
		}
		return parsed, nil
	case *spec.ItemRef:
		if v.Obj != nil {
			return itemObjectJSON(v.Obj), nil
		}
		return jsonString(v.ID), nil
	case *spec.Item:
		return itemObjectJSON(v), nil
	case spec.Triple:
		return jsonArray{
			jsonNumber(strconv.FormatInt(v.X, 10)),
			jsonNumber(strconv.FormatInt(v.Y, 10)),
			jsonNumber(strconv.FormatInt(v.Z, 10)),
		}, nil
	}
	return nil, fmt.Errorf("unsupported value %T", v)
}

// itemObjectJSON writes the `{id, count?}` item object form.
func itemObjectJSON(it *spec.Item) *jsonObject {
	obj := newJSONObject()
	obj.setString("id", it.ID)
	if it.Count != nil {
		obj.setInt("count", *it.Count)
	}
	return obj
}

// renderableItem is the icon form the plan specifies: {item: "<id>"}.
func renderableItem(id string) *jsonObject {
	obj := newJSONObject()
	obj.setString("item", id)
	return obj
}

// questlogSortOrder: authored sort_order, then the deprecated authored
// `order` alias, then chapter Number × 1000 + 0-based document position.
func questlogSortOrder(chapterOrder, position int, q *spec.Quest) int {
	switch {
	case q.SortOrderSet:
		return q.SortOrder
	case q.OrderSet:
		return q.Order
	default:
		return chapterOrder*1000 + position
	}
}

// questlogTitle mirrors the FTB prose rule (internal/emit/text.go): authored
// title, else the first item objective's item name, else the prettified spec
// id. Questlog's item objectives all carry an `item` field; an object-form
// predicate is read from its raw JSON.
func questlogTitle(q *spec.Quest) string {
	if q.Title != "" {
		return q.Title
	}
	if id, ok := firstItemObjectiveID(q); ok {
		return prettify(id)
	}
	return prettify(q.ID)
}

func firstItemObjectiveID(q *spec.Quest) (string, bool) {
	for _, o := range q.Objectives {
		if !strings.HasPrefix(o.Type, "questlog:item_") {
			continue
		}
		f, ok := o.Field("item")
		if !ok {
			continue
		}
		switch v := f.Value.(type) {
		case spec.String:
			return string(v), true
		case *spec.ItemRef:
			return v.ID, true
		case spec.RawJSON:
			var obj struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(v.Raw, &obj); err == nil && obj.ID != "" {
				return obj.ID, true
			}
		}
	}
	return "", false
}
