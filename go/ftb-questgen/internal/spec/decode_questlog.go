package spec

// Questlog spec decoding (QUESTLOG-PLAN.md §4, Q2).
//
// Specs are authored in the target's own vocabulary (§1 "Spec vocabulary"):
// a Questlog spec carries `questlog:item_obtain`, not FTB `item`, and the
// quest-only fields are the Questlog ones. The raw shapes below are
// deliberately separate from decode.go's FTB shapes, so DisallowUnknownFields
// enforces both directions of the lossy-translation rule: an FTB layout field
// (shape/size/subtitle/tables/module/locale) on a questlog spec is an unknown
// field, and a Questlog-only field on an FTB spec is an unknown field. The
// error names the offending key; decodeQuestlogSpec also prefixes the
// target marker so the message points at the reason (§4 "Lossy by design").
//
// Field shapes follow schemas/questlog/ (the field-level truth) only as far
// as the decode layer can check them cheaply: resource-location/tag string
// patterns, object key sets, required keys, arrays non-empty, nested
// objective/reward recursion, and bounds as numbers. The draft-2020-12 JSON
// Schema documents own the deeper checks (minimums, enums) in the QL gates
// (QUESTLOG-PLAN.md §5 QL2); the Go registry's required-field sets are
// pinned by questlog_reference_test.go.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"ftb-questgen/internal/schema"
)

var (
	// resourceLocationRe mirrors common.json#/$defs/resourceLocation.
	resourceLocationRe = regexp.MustCompile(`^[a-z0-9_.-]+:[a-z0-9/._-]+$`)
	// tagOrResourceRe mirrors common.json#/$defs/tagOrRL.
	tagOrResourceRe = regexp.MustCompile(`^#?[a-z0-9_.-]+:[a-z0-9/._-]+$`)
	// questlogQuestIDRe is the Questlog path charset from QUESTLOG-PLAN §3
	// (`[a-z0-9_./-]`; the file IS the id). QL1 owns the full file/id and
	// case-collision checks; this only keeps obviously unusable spec ids out.
	questlogQuestIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_./-]*$`)
)

// rawQuestlogSpec accepts exactly the Questlog vocabulary. No module, locale
// or tables: those are FTB emission concepts with no Questlog meaning.
type rawQuestlogSpec struct {
	Schema   *string              `json:"schema"`
	Target   *string              `json:"target"`
	Chapters []rawQuestlogChapter `json:"chapters"`
}

type rawQuestlogChapter struct {
	Filename       string             `json:"filename"`
	Number         *int               `json:"number"` // spec-side order; emitted as the chapter `order` (Q3)
	Name           string             `json:"name"`   // Questlog's chapter display name
	Translatable   *bool              `json:"translatable"`
	Icon           string             `json:"icon"`
	DefaultChapter *bool              `json:"default_chapter"`
	Hidden         *bool              `json:"hidden"`
	HideWhenEmpty  *bool              `json:"hide_when_empty"`
	Quests         []rawQuestlogQuest `json:"quests"`
}

type rawQuestlogQuest struct {
	ID                string            `json:"id"`
	Title             string            `json:"title"`
	Description       []string          `json:"description"`
	Icon              string            `json:"icon"`
	Dependencies      []string          `json:"dependencies"` // kept; lowered to requirements in QL4
	Objectives        []json.RawMessage `json:"objectives"`
	Rewards           []json.RawMessage `json:"rewards"`
	SortOrder         *int              `json:"sort_order"`
	Order             *int              `json:"order"` // deprecated alias; Validate warns
	Hidden            *bool             `json:"hidden"`
	HideWhenCompleted *bool             `json:"hide_when_completed"`
	Repeatable        *bool             `json:"repeatable"`
	Global            *bool             `json:"global"`
	IncludeInMain     *bool             `json:"include_in_main"`
	ToastOnUnlock     *bool             `json:"toast_on_unlock"`
	ToastOnComplete   *bool             `json:"toast_on_complete"`
	ShowPopupOnUnlock *bool             `json:"show_popup_on_unlock"`
}

func decodeQuestlogSpec(data []byte) (*Spec, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	d.UseNumber()

	var raw rawQuestlogSpec
	if err := d.Decode(&raw); err != nil {
		return nil, fmt.Errorf("spec: target: questlog: %w", err)
	}

	es := errors{}
	sp := &Spec{Target: schema.TargetQuestlog}

	if raw.Schema != nil {
		sp.Schema = *raw.Schema
		if sp.Schema != SchemaName {
			es = append(es, fmt.Errorf("schema: %q is not %q", sp.Schema, SchemaName))
		}
	}
	for i, rc := range raw.Chapters {
		c, cerr := decodeQuestlogChapter(rc, fmt.Sprintf("chapters[%d]", i))
		if cerr != nil {
			es = append(es, cerr)
			continue
		}
		sp.Chapters = append(sp.Chapters, c)
	}
	return sp, es.err()
}

func decodeQuestlogChapter(rc rawQuestlogChapter, path string) (*Chapter, error) {
	c := &Chapter{
		Filename: rc.Filename,
		Title:    rc.Name, // Questlog vocabulary; the FTB `title` key is an unknown field here
		Icon:     rc.Icon,
	}
	if rc.Number != nil {
		c.Number, c.NumberSet = *rc.Number, true
	}
	if rc.Translatable != nil {
		c.Translatable, c.TranslatableSet = *rc.Translatable, true
	}
	if rc.DefaultChapter != nil {
		c.DefaultChapter, c.DefaultChapterSet = *rc.DefaultChapter, true
	}
	if rc.Hidden != nil {
		c.Hidden, c.HiddenSet = *rc.Hidden, true
	}
	if rc.HideWhenEmpty != nil {
		c.HideWhenEmpty, c.HideWhenEmptySet = *rc.HideWhenEmpty, true
	}

	es := errors{}
	for i, rq := range rc.Quests {
		q, qerr := decodeQuestlogQuest(rq, fmt.Sprintf("%s.quests[%d]", path, i))
		if qerr != nil {
			es = append(es, qerr)
			continue
		}
		c.Quests = append(c.Quests, q)
	}
	return c, es.err()
}

func decodeQuestlogQuest(rq rawQuestlogQuest, path string) (*Quest, error) {
	q := &Quest{
		ID:           rq.ID,
		Title:        rq.Title,
		Icon:         rq.Icon,
		Description:  rq.Description,
		Dependencies: rq.Dependencies,
	}
	if rq.SortOrder != nil {
		q.SortOrder, q.SortOrderSet = *rq.SortOrder, true
	}
	if rq.Order != nil {
		q.Order, q.OrderSet = *rq.Order, true
	}
	if rq.Hidden != nil {
		q.Hidden, q.HiddenSet = *rq.Hidden, true
	}
	if rq.HideWhenCompleted != nil {
		q.HideWhenCompleted, q.HideWhenCompletedSet = *rq.HideWhenCompleted, true
	}
	if rq.Repeatable != nil {
		q.Repeatable, q.RepeatableSet = *rq.Repeatable, true
	}
	if rq.Global != nil {
		q.Global, q.GlobalSet = *rq.Global, true
	}
	if rq.IncludeInMain != nil {
		q.IncludeInMain, q.IncludeInMainSet = *rq.IncludeInMain, true
	}
	if rq.ToastOnUnlock != nil {
		q.ToastOnUnlock, q.ToastOnUnlockSet = *rq.ToastOnUnlock, true
	}
	if rq.ToastOnComplete != nil {
		q.ToastOnComplete, q.ToastOnCompleteSet = *rq.ToastOnComplete, true
	}
	if rq.ShowPopupOnUnlock != nil {
		q.ShowPopupOnUnlock, q.ShowPopupOnUnlockSet = *rq.ShowPopupOnUnlock, true
	}

	es := errors{}
	for i, raw := range rq.Objectives {
		o, oerr := decodeObjectFor(raw, schema.KindObjective, schema.TargetQuestlog, fmt.Sprintf("%s.objectives[%d]", path, i))
		if oerr != nil {
			es = append(es, oerr)
			continue
		}
		q.Objectives = append(q.Objectives, o)
	}
	for i, raw := range rq.Rewards {
		o, oerr := decodeObjectFor(raw, schema.KindReward, schema.TargetQuestlog, fmt.Sprintf("%s.rewards[%d]", path, i))
		if oerr != nil {
			es = append(es, oerr)
			continue
		}
		q.Rewards = append(q.Rewards, o)
	}
	return q, es.err()
}

// -----------------------------------------------------------------------
// Questlog value shapes. Each returns the authored JSON as a JSON value
// once the structure is checked, so the review artifact round-trips; the
// canonical writer is Q3's job.

func decodeQLResourceLocation(raw json.RawMessage, path string) (Value, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("%s: expected a resource location string (namespace:path)", path)
	}
	if !resourceLocationRe.MatchString(s) {
		return nil, fmt.Errorf("%s: %q is not a resource location (expected lowercase namespace:path)", path, s)
	}
	return String(s), nil
}

func decodeQLTagOrRL(raw json.RawMessage, path string) (Value, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("%s: expected a registry id or #tag string", path)
	}
	if !tagOrResourceRe.MatchString(s) {
		return nil, fmt.Errorf("%s: %q is not a registry id or #tag (expected namespace:path, optionally prefixed with #)", path, s)
	}
	return String(s), nil
}

func decodeQLItemPredicate(raw json.RawMessage, path string) (Value, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if !tagOrResourceRe.MatchString(s) {
			return nil, fmt.Errorf("%s: %q is not an item id or #tag", path, s)
		}
		return String(s), nil
	}
	return qlItemObject(raw, path, tagOrResourceRe, "an item id or #tag", true)
}

func decodeQLRenderable(raw json.RawMessage, path string) (Value, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if !resourceLocationRe.MatchString(s) {
			return nil, fmt.Errorf("%s: %q is not a renderable item id", path, s)
		}
		return String(s), nil
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("%s: expected a renderable (item id, {texture}, or {item})", path)
	}
	es := errors{}
	_, hasTexture := obj["texture"]
	_, hasItem := obj["item"]
	for _, key := range sortedQLKeys(obj) {
		switch key {
		case "texture", "item":
		default:
			es = append(es, fmt.Errorf("%s: unknown renderable field %q", path, key))
		}
	}
	switch {
	case hasTexture && hasItem:
		es = append(es, fmt.Errorf("%s: renderable carries both \"texture\" and \"item\"", path))
	case hasTexture:
		if _, err := decodeQLResourceLocation(obj["texture"], path+".texture"); err != nil {
			es = append(es, err)
		}
	case hasItem:
		itemRaw := obj["item"]
		var id string
		if err := json.Unmarshal(itemRaw, &id); err == nil {
			if !resourceLocationRe.MatchString(id) {
				es = append(es, fmt.Errorf("%s.item: %q is not an item id", path, id))
			}
		} else if _, err := qlItemObject(itemRaw, path+".item", resourceLocationRe, "an item id (namespace:path)", false); err != nil {
			es = append(es, err)
		}
	default:
		es = append(es, fmt.Errorf("%s: renderable needs \"texture\" or \"item\"", path))
	}
	if len(es) > 0 {
		return nil, es.err()
	}
	return RawJSON{Raw: append(json.RawMessage(nil), raw...)}, nil
}

// qlItemObject validates the `{id, count?, components?}` item form shared by
// item predicates and renderables. idRe is the schema's tagOrRL for a
// predicate (a `#tag` is legal there) and resourceLocation for an actual
// item stack.
func qlItemObject(raw json.RawMessage, path string, idRe *regexp.Regexp, idDesc string, matcherComponents bool) (Value, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("%s: expected an item object {id, count?, components?}", path)
	}
	es := errors{}
	for _, key := range sortedQLKeys(obj) {
		switch key {
		case "id", "count", "components":
		default:
			es = append(es, fmt.Errorf("%s: unknown item object field %q", path, key))
		}
	}
	idRaw, ok := obj["id"]
	if !ok {
		es = append(es, fmt.Errorf("%s: item object is missing \"id\"", path))
	} else {
		var id string
		if err := json.Unmarshal(idRaw, &id); err != nil {
			es = append(es, fmt.Errorf("%s: item object \"id\" must be a string", path))
		} else if !idRe.MatchString(id) {
			es = append(es, fmt.Errorf("%s: %q is not %s", path, id, idDesc))
		}
	}
	if countRaw, ok := obj["count"]; ok {
		if _, err := decodeNumber(countRaw, path+".count", schema.ShapeInt); err != nil {
			es = append(es, err)
		}
	}
	if compRaw, ok := obj["components"]; ok {
		if matcherComponents {
			if _, err := decodeQLComponentMatcher(compRaw, path+".components"); err != nil {
				es = append(es, err)
			}
		} else if err := qlRequireObject(compRaw, path+".components", "components"); err != nil {
			es = append(es, err)
		}
	}
	if len(es) > 0 {
		return nil, es.err()
	}
	return RawJSON{Raw: append(json.RawMessage(nil), raw...)}, nil
}

func decodeQLComponentMatcher(raw json.RawMessage, path string) (Value, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("%s: expected a component matching object", path)
	}
	if len(obj) == 0 {
		return nil, fmt.Errorf("%s: a component matcher needs at least one component", path)
	}
	es := errors{}
	for _, key := range sortedQLKeys(obj) {
		v := obj[key]
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			continue
		}
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(v, &nested); err == nil {
			continue
		}
		es = append(es, fmt.Errorf("%s: component %q must be a string or object", path, key))
	}
	if len(es) > 0 {
		return nil, es.err()
	}
	return RawJSON{Raw: append(json.RawMessage(nil), raw...)}, nil
}

func decodeQLObjectiveRef(raw json.RawMessage, path string) (Value, error) {
	if _, err := decodeObjectFor(raw, schema.KindObjective, schema.TargetQuestlog, path); err != nil {
		return nil, err
	}
	return RawJSON{Raw: append(json.RawMessage(nil), raw...)}, nil
}

func decodeQLObjectiveList(raw json.RawMessage, path string) (Value, error) {
	return decodeQLObjectList(raw, path, schema.KindObjective, "objective")
}

func decodeQLRewardList(raw json.RawMessage, path string) (Value, error) {
	return decodeQLObjectList(raw, path, schema.KindReward, "reward")
}

func decodeQLObjectList(raw json.RawMessage, path string, kind schema.Kind, what string) (Value, error) {
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, fmt.Errorf("%s: expected an array of %s objects", path, what)
	}
	if len(arr) == 0 {
		return nil, fmt.Errorf("%s: expected at least one %s", path, what)
	}
	es := errors{}
	for i, item := range arr {
		if _, err := decodeObjectFor(item, kind, schema.TargetQuestlog, fmt.Sprintf("%s[%d]", path, i)); err != nil {
			es = append(es, err)
		}
	}
	if len(es) > 0 {
		return nil, es.err()
	}
	return RawJSON{Raw: append(json.RawMessage(nil), raw...)}, nil
}

func decodeQLRewardEntries(raw json.RawMessage, path string) (Value, error) {
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, fmt.Errorf("%s: expected an array of {weight, reward} entries", path)
	}
	if len(arr) == 0 {
		return nil, fmt.Errorf("%s: expected at least one reward entry", path)
	}
	es := errors{}
	for i, entry := range arr {
		ep := fmt.Sprintf("%s[%d]", path, i)
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(entry, &fields); err != nil {
			es = append(es, fmt.Errorf("%s: expected a {weight, reward} object", ep))
			continue
		}
		for _, key := range sortedQLKeys(fields) {
			switch key {
			case "weight", "reward":
			default:
				es = append(es, fmt.Errorf("%s: unknown field %q for a random reward entry", ep, key))
			}
		}
		if weightRaw, ok := fields["weight"]; ok {
			if _, err := decodeNumber(weightRaw, ep+".weight", schema.ShapeFloat); err != nil {
				es = append(es, err)
			}
		}
		rewardRaw, ok := fields["reward"]
		if !ok {
			es = append(es, fmt.Errorf("%s: field \"reward\" is required for a random reward entry", ep))
			continue
		}
		if _, err := decodeObjectFor(rewardRaw, schema.KindReward, schema.TargetQuestlog, ep+".reward"); err != nil {
			es = append(es, err)
		}
	}
	if len(es) > 0 {
		return nil, es.err()
	}
	return RawJSON{Raw: append(json.RawMessage(nil), raw...)}, nil
}

func decodeQLBounds(raw json.RawMessage, path string) (Value, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("%s: expected a bounds object {minX, minY, minZ, maxX, maxY, maxZ}", path)
	}
	es := errors{}
	for _, key := range sortedQLKeys(obj) {
		switch key {
		case "minX", "minY", "minZ", "maxX", "maxY", "maxZ":
			if _, err := decodeNumber(obj[key], path+"."+key, schema.ShapeFloat); err != nil {
				es = append(es, err)
			}
		default:
			es = append(es, fmt.Errorf("%s: unknown bounds field %q", path, key))
		}
	}
	if len(es) > 0 {
		return nil, es.err()
	}
	return RawJSON{Raw: append(json.RawMessage(nil), raw...)}, nil
}

func qlRequireObject(raw json.RawMessage, path, what string) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("%s: expected a %s object", path, what)
	}
	return nil
}

// sortedQLKeys keeps the new Questlog decode's aggregated error order
// deterministic (map iteration is not, AGENTS.md #5).
func sortedQLKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// questlogPathSegmentsSafe rejects `..`, empty and absolute segments in a
// spec-local quest id. QL1 owns the rest of the file/id rules.
func questlogPathSegmentsSafe(id string) bool {
	if id == "" || strings.HasPrefix(id, "/") || strings.HasSuffix(id, "/") {
		return false
	}
	for _, seg := range strings.Split(id, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}
