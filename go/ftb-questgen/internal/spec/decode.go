package spec

// Strict JSON decoding (PLAN.md §6.7: specs are data; unknown keys are
// errors). stdlib encoding/json only; YAML arrives in M8 and swaps this
// file, not the model.
//
// Structure is decoded with json.Decoder + DisallowUnknownFields, which
// covers every struct level (spec, chapter, quest, table). Task, reward and
// table-entry objects are per-type — they decode into
// map[string]json.RawMessage and are validated field-by-field against
// internal/schema's registry, where the unknown-key rule is enforced
// directly.
//
// All decode problems are collected (not first-error) and returned joined,
// so one `spec check` run names every mistake in the document. Paths in the
// messages follow the document ("chapters[0].quests[2].tasks[1]").

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"ftb-questgen/internal/schema"
)

// Decode parses spec JSON. Unknown keys anywhere are errors; the returned
// error aggregates every problem found (nil when the document is clean).
// Field shapes are checked here; structural and cross-reference rules are
// Validate's job.
//
// The optional `target` marker selects the vocabulary (QUESTLOG-PLAN.md §1):
// omitted means FTB, so every pre-Questlog document decodes exactly as it
// did before this marker existed. A document carrying FTB-only fields with
// target questlog (or the reverse) is rejected by the target-specific raw
// shapes, not translated silently (§4 "Lossy by design").
func Decode(data []byte) (*Spec, error) {
	target, present, err := peekTarget(data)
	if err != nil {
		if _, unknown := err.(*unknownTargetError); unknown {
			return nil, fmt.Errorf("spec: %w", err)
		}
		// The probe only failed because the document is not a JSON object
		// with the spec top level; let the FTB decoder produce the message
		// this function has always returned for such input.
		return decodeFTBSpec(data)
	}
	if !present {
		target = schema.TargetFTB
	}
	return decodeFor(data, target)
}

// DecodeAs parses spec data as the given target. It backs
// `spec check --target`: an explicit marker in the document must agree with
// the requested target, while an omitted marker takes the argument as its
// default. One target per spec (QUESTLOG-PLAN.md §1, §8).
func DecodeAs(data []byte, target schema.Target) (*Spec, error) {
	marked, present, err := peekTarget(data)
	if err != nil {
		if _, unknown := err.(*unknownTargetError); unknown {
			return nil, fmt.Errorf("spec: %w", err)
		}
		return decodeFor(data, target)
	}
	if present && marked != target {
		return nil, fmt.Errorf("spec: target: %q does not match the requested target %q (one target per spec; QUESTLOG-PLAN.md §1)", marked, target)
	}
	return decodeFor(data, target)
}

func decodeFor(data []byte, target schema.Target) (*Spec, error) {
	if target == schema.TargetQuestlog {
		return decodeQuestlogSpec(data)
	}
	return decodeFTBSpec(data)
}

// questlogOnlySpecField names a spec key the Questlog target defines but the
// FTB target does not. When one appears in an FTB spec, the historical
// "unknown field" error is kept and a hint points at the target marker
// (QUESTLOG-PLAN.md §4 "Lossy by design"). Only the message changes: the
// accepted/rejected decision is exactly the pre-Questlog one, so the FTB
// path's behavior (and every existing FTB test) is unchanged.
var questlogOnlySpecField = map[string]bool{
	"objectives":           true,
	"sort_order":           true,
	"order":                true,
	"hidden":               true,
	"hide_when_completed":  true,
	"repeatable":           true,
	"global":               true,
	"include_in_main":      true,
	"toast_on_unlock":      true,
	"toast_on_complete":    true,
	"show_popup_on_unlock": true,
	"translatable":         true,
	"default_chapter":      true,
	"hide_when_empty":      true,
	"name":                 true, // the Questlog chapter display name; FTB uses `title`
}

// ftbDecodeError appends the target hint to an unknown-field error when the
// rejected key is one the Questlog vocabulary defines. Any other decode
// error passes through untouched.
func ftbDecodeError(err error) error {
	const prefix = `json: unknown field "`
	msg := err.Error()
	if !strings.HasPrefix(msg, prefix) {
		return err
	}
	rest := strings.TrimPrefix(msg, prefix)
	end := strings.IndexByte(rest, '"')
	if end < 0 || !questlogOnlySpecField[rest[:end]] {
		return err
	}
	return fmt.Errorf("%s (a Questlog-only field: this spec's target is %q; add \"target\": %q or remove the key)", msg, schema.TargetFTB, schema.TargetQuestlog)
}

// unknownTargetError is separate from a JSON probe failure so Decode can
// still hand malformed documents to the FTB decoder for its historical
// error message.
type unknownTargetError struct{ value string }

func (e *unknownTargetError) Error() string {
	return fmt.Sprintf("target: %q is not %q or %q (one target per spec; QUESTLOG-PLAN.md §1)", e.value, schema.TargetFTB, schema.TargetQuestlog)
}

// peekTarget reads only the optional target marker. A JSON decode failure
// here (array root, syntax error) is returned as-is; the caller falls back
// to the target-specific decoder for the canonical message.
func peekTarget(data []byte) (schema.Target, bool, error) {
	var probe struct {
		Target *string `json:"target"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return "", false, err
	}
	if probe.Target == nil {
		return schema.TargetFTB, false, nil
	}
	t := schema.Target(*probe.Target)
	if !t.Valid() {
		return "", false, &unknownTargetError{value: *probe.Target}
	}
	return t, true, nil
}

// decodeFTBSpec is the original decoder: the FTB path stays byte-identical.
func decodeFTBSpec(data []byte) (*Spec, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	d.UseNumber()

	var raw rawSpec
	if err := d.Decode(&raw); err != nil {
		return nil, fmt.Errorf("spec: %w", ftbDecodeError(err))
	}

	es := errors{}
	sp := &Spec{Target: schema.TargetFTB}

	if raw.Target != nil {
		// decodeFor already dispatched on a valid marker; keep the model
		// honest for direct callers.
		sp.Target = schema.Target(*raw.Target)
	}
	if raw.Schema != nil {
		sp.Schema = *raw.Schema
		if sp.Schema != SchemaName {
			es = append(es, fmt.Errorf("schema: %q is not %q", sp.Schema, SchemaName))
		}
	}
	if raw.Module != nil {
		module, err := decodeModule(*raw.Module)
		if err != nil {
			es = append(es, err)
		} else {
			sp.Module, sp.ModuleSet = module, true
			if sp.Module < 0x70 || sp.Module > 0x7F {
				es = append(es, fmt.Errorf("module: %d is outside the reserved block for generated content (0x70–0x7F)", sp.Module))
			}
		}
	}
	if raw.Locale != nil {
		sp.Locale = *raw.Locale
		if !langLocaleRe.MatchString(sp.Locale) {
			es = append(es, fmt.Errorf("locale: %q is not a locale name", sp.Locale))
		}
	}
	for _, rt := range raw.Tables {
		t, terr := decodeTable(rt, "tables")
		if terr != nil {
			es = append(es, terr)
			continue
		}
		sp.Tables = append(sp.Tables, t)
	}
	for i, rc := range raw.Chapters {
		c, cerr := decodeChapter(rc, fmt.Sprintf("chapters[%d]", i))
		if cerr != nil {
			es = append(es, cerr)
			continue
		}
		sp.Chapters = append(sp.Chapters, c)
	}

	return sp, es.err()
}

func decodeModule(v json.RawMessage) (int, error) {
	var s string
	if err := json.Unmarshal(v, &s); err == nil {
		m, err := parseModuleText(s)
		if err != nil {
			return 0, err
		}
		return m, nil
	}
	var n json.Number
	if err := json.Unmarshal(v, &n); err == nil {
		i, err := n.Int64()
		if err != nil {
			return 0, fmt.Errorf("module: %s is not an integer module number", n.String())
		}
		if i < 0 || i > 0xFF {
			return 0, fmt.Errorf("module: %d is outside 0–255", i)
		}
		return int(i), nil
	}
	return 0, fmt.Errorf("module: expected a number or a \"0x70\"-style string")
}

func parseModuleText(s string) (int, error) {
	// Mirror qid.ParseModule (fuqids.parse_module: int(text, 0)).
	i, err := strconv.ParseInt(s, 0, 64)
	if err != nil {
		return 0, fmt.Errorf("module: %q is not a number", s)
	}
	if i < 0 || i > 0xFF {
		return 0, fmt.Errorf("module: %d is outside 0–255", i)
	}
	return int(i), nil
}

// -----------------------------------------------------------------------
// raw shapes — the structs json.Unmarshal fills, one per spec level.
// Unknown JSON keys error (DisallowUnknownFields); pointers distinguish
// "absent" from zero.

type rawSpec struct {
	Schema   *string          `json:"schema"`
	Target   *string          `json:"target"`
	Module   *json.RawMessage `json:"module"`
	Locale   *string          `json:"locale"`
	Chapters []rawChapter     `json:"chapters"`
	Tables   []rawTable       `json:"tables"`
}

type rawChapter struct {
	Filename            string     `json:"filename"`
	Number              *int       `json:"number"`
	Title               string     `json:"title"`
	Subtitle            string     `json:"subtitle"`
	GroupTitle          string     `json:"group_title"`
	Icon                string     `json:"icon"`
	DefaultQuestShape   string     `json:"default_quest_shape"`
	HideDependencyLines *bool      `json:"hide_dependency_lines"`
	Quests              []rawQuest `json:"quests"`
	Tables              []rawTable `json:"tables"`
}

type rawQuest struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	Subtitle     string            `json:"subtitle"`
	Icon         string            `json:"icon"`
	Shape        string            `json:"shape"`
	Size         *float64          `json:"size"`
	Description  []string          `json:"description"`
	Dependencies []string          `json:"dependencies"`
	Tasks        []json.RawMessage `json:"tasks"`
	Rewards      []json.RawMessage `json:"rewards"`
	Tables       []rawTable        `json:"tables"`
}

type rawTable struct {
	Name        string            `json:"name"`
	Filename    string            `json:"filename"`
	Title       string            `json:"title"`
	UseTitle    *bool             `json:"use_title"`
	Icon        string            `json:"icon"`
	LootSize    *int              `json:"loot_size"`
	EmptyWeight *int              `json:"empty_weight"`
	Rewards     []json.RawMessage `json:"rewards"`
}

func decodeChapter(rc rawChapter, path string) (*Chapter, error) {
	c := &Chapter{
		Filename:     rc.Filename,
		Title:        rc.Title,
		Subtitle:     rc.Subtitle,
		GroupTitle:   rc.GroupTitle,
		Icon:         rc.Icon,
		DefaultShape: rc.DefaultQuestShape,
	}
	if rc.Number != nil {
		c.Number, c.NumberSet = *rc.Number, true
	}
	if rc.HideDependencyLines != nil {
		c.HideDeps, c.HideDepsSet = *rc.HideDependencyLines, true
	}
	es := errors{}
	for i, rq := range rc.Quests {
		q, qerr := decodeQuest(rq, fmt.Sprintf("%s.quests[%d]", path, i))
		if qerr != nil {
			es = append(es, qerr)
			continue
		}
		c.Quests = append(c.Quests, q)
	}
	for i, rt := range rc.Tables {
		t, terr := decodeTable(rt, fmt.Sprintf("%s.tables[%d]", path, i))
		if terr != nil {
			es = append(es, terr)
			continue
		}
		c.Tables = append(c.Tables, t)
	}
	return c, es.err()
}

func decodeQuest(rq rawQuest, path string) (*Quest, error) {
	q := &Quest{
		ID:           rq.ID,
		Title:        rq.Title,
		Subtitle:     rq.Subtitle,
		Icon:         rq.Icon,
		Shape:        rq.Shape,
		Description:  rq.Description,
		Dependencies: rq.Dependencies,
	}
	if rq.Size != nil {
		q.Size, q.SizeSet = *rq.Size, true
	}
	es := errors{}
	for i, raw := range rq.Tasks {
		o, oerr := decodeObject(raw, schema.KindTask, fmt.Sprintf("%s.tasks[%d]", path, i))
		if oerr != nil {
			es = append(es, oerr)
			continue
		}
		q.Tasks = append(q.Tasks, o)
	}
	for i, raw := range rq.Rewards {
		o, oerr := decodeObject(raw, schema.KindReward, fmt.Sprintf("%s.rewards[%d]", path, i))
		if oerr != nil {
			es = append(es, oerr)
			continue
		}
		q.Rewards = append(q.Rewards, o)
	}
	for i, rt := range rq.Tables {
		t, terr := decodeTable(rt, fmt.Sprintf("%s.tables[%d]", path, i))
		if terr != nil {
			es = append(es, terr)
			continue
		}
		q.Tables = append(q.Tables, t)
	}
	return q, es.err()
}

func decodeTable(rt rawTable, path string) (*Table, error) {
	t := &Table{
		Name:     rt.Name,
		Filename: rt.Filename,
		Title:    rt.Title,
		Icon:     rt.Icon,
	}
	if rt.UseTitle != nil {
		t.UseTitle, t.UseTitleSet = *rt.UseTitle, true
	}
	if rt.LootSize != nil {
		t.LootSize = *rt.LootSize
	}
	if rt.EmptyWeight != nil {
		t.EmptyWeight = *rt.EmptyWeight
	}
	es := errors{}
	for i, raw := range rt.Rewards {
		o, oerr := decodeObject(raw, schema.KindReward, fmt.Sprintf("%s.rewards[%d]", path, i))
		if oerr != nil {
			es = append(es, oerr)
			continue
		}
		t.Rewards = append(t.Rewards, o)
	}
	return t, es.err()
}

// decodeObject decodes one FTB task/reward/table-entry object against the
// FTB registry. Fields come back sorted by name.
func decodeObject(raw json.RawMessage, kind schema.Kind, path string) (*Object, error) {
	return decodeObjectFor(raw, kind, schema.TargetFTB, path)
}

// decodeObjectFor decodes one task/objective/reward/table-entry object
// against the registry of its target: type known, every key accounted for
// (unknown keys are errors, §6.7), required fields present, shapes
// conformant. Fields come back sorted by name. The FTB target sees exactly
// the pre-Questlog behavior; the Questlog target resolves objectives
// (KindObjective) and rewards through questlog.go and accepts the mod's
// unprefixed type spelling, normalizing it to the canonical full id.
func decodeObjectFor(raw json.RawMessage, kind schema.Kind, target schema.Target, path string) (*Object, error) {
	es := errors{}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("%s: object expected (%v)", path, err)
	}

	typeRaw, ok := fields["type"]
	if !ok {
		return nil, fmt.Errorf("%s: missing `type`", path)
	}
	var typeName string
	if err := json.Unmarshal(typeRaw, &typeName); err != nil {
		return nil, fmt.Errorf("%s: `type` must be a string", path)
	}
	if target == schema.TargetQuestlog && !strings.Contains(typeName, ":") {
		// QuestObjectiveRegistry.create prepends `questlog:` — the modifier
		// accepts the unprefixed spelling, so the spec does too and stores
		// the canonical id.
		typeName = "questlog:" + typeName
	}
	ty, ok := schema.LookupFor(target, kind, typeName)
	if !ok {
		return nil, fmt.Errorf("%s: unknown %s type %q", path, kind, typeName)
	}
	o := &Object{Kind: kind, Type: typeName}

	// Extra keys the model allows per kind beyond the registry's own
	// fields: FTB reward pass-throughs and `weight` on table entries. The
	// Questlog registry carries neither, so those keys stay unknown there.
	extra := map[string]schema.Shape{}
	if target == schema.TargetFTB && kind == schema.KindReward {
		for _, f := range schema.PassThrough(kind) {
			extra[f.Name] = f.Shape
		}
	}

	// FTB table entries are validated as rewards here; their one additional
	// field is `weight` (decoded below as a float shape).
	for key, raw := range fields {
		switch key {
		case "type":
			continue
		case "weight":
			if target != schema.TargetFTB || kind != schema.KindReward {
				es = append(es, unknownField(path, key, kind, typeName))
				continue
			}
			fv, ferr := decodeNumber(raw, path+".weight", schema.ShapeFloat)
			if ferr != nil {
				es = append(es, ferr)
				continue
			}
			o.Fields = append(o.Fields, Field{Name: "weight", Value: fv})
		default:
			if shape, isExtra := extra[key]; isExtra {
				fv, ferr := decodeValue(raw, path+"."+key, shape)
				if ferr != nil {
					es = append(es, ferr)
					continue
				}
				if shape == schema.ShapeString {
					if err := schema.AutoMode(string(fv.(String))); err != nil {
						es = append(es, fmt.Errorf("%s.%s: %v", path, key, err))
						continue
					}
				}
				o.Fields = append(o.Fields, Field{Name: key, Value: fv})
				continue
			}
			reg, isRegistry := ty.Field(key)
			if !isRegistry {
				es = append(es, unknownField(path, key, kind, typeName))
				continue
			}
			fv, ferr := decodeValue(raw, path+"."+key, reg.Shape)
			if ferr != nil {
				es = append(es, ferr)
				continue
			}
			o.Fields = append(o.Fields, Field{Name: key, Value: fv})
		}
	}
	for _, f := range ty.Fields {
		if !f.Required {
			continue
		}
		if _, ok := fields[f.Name]; !ok {
			es = append(es, fmt.Errorf("%s: field %q is required for %s type %q", path, f.Name, kind, typeName))
		}
	}
	sortFields(o.Fields)
	return o, es.err()
}

func unknownField(path, key string, kind schema.Kind, typeName string) error {
	return fmt.Errorf("%s: unknown field %q for %s type %q (specs are strict — typo'd keys must not build silently)", path, key, kind, typeName)
}

func sortFields(fields []Field) {
	sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
}

// decodeValue converts one raw JSON value to the shape the registry names.
func decodeValue(raw json.RawMessage, path string, shape schema.Shape) (Value, error) {
	switch shape {
	case schema.ShapeString:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("%s: expected a string", path)
		}
		return String(s), nil
	case schema.ShapeInt, schema.ShapeLong, schema.ShapeFloat:
		return decodeNumber(raw, path, shape)
	case schema.ShapeBool:
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, fmt.Errorf("%s: expected a boolean", path)
		}
		return Bool(b), nil
	case schema.ShapeItem:
		return decodeItem(raw, path)
	case schema.ShapeItemRef:
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			if !validItemID(s) {
				return nil, itemIDError(path, s)
			}
			return &ItemRef{ID: s}, nil
		}
		item, err := decodeItem(raw, path)
		if err != nil {
			return nil, err
		}
		return &ItemRef{ID: item.ID, Obj: item}, nil
	case schema.ShapeTriple:
		var arr []json.Number
		if err := json.Unmarshal(raw, &arr); err != nil || len(arr) != 3 {
			return nil, fmt.Errorf("%s: expected three numbers [x, y, z]", path)
		}
		var t Triple
		for i, n := range arr {
			v, err := n.Int64()
			if err != nil {
				return nil, fmt.Errorf("%s: position values must be integers", path)
			}
			switch i {
			case 0:
				t.X = v
			case 1:
				t.Y = v
			case 2:
				t.Z = v
			}
		}
		return t, nil
	case schema.ShapeTable:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("%s: expected a table name (string)", path)
		}
		if !nameRe.MatchString(s) {
			return nil, fmt.Errorf("%s: %q is not a table name", path, s)
		}
		return String(s), nil

	// Questlog shapes (questlog.go). These never appear in the FTB
	// registry, so adding them here cannot change FTB decode behavior.
	case schema.ShapeRL:
		return decodeQLResourceLocation(raw, path)
	case schema.ShapeTagOrRL:
		return decodeQLTagOrRL(raw, path)
	case schema.ShapeItemPredicate:
		return decodeQLItemPredicate(raw, path)
	case schema.ShapeRenderable:
		return decodeQLRenderable(raw, path)
	case schema.ShapeComponentMatcher:
		return decodeQLComponentMatcher(raw, path)
	case schema.ShapeObjectiveRef:
		return decodeQLObjectiveRef(raw, path)
	case schema.ShapeObjectiveList:
		return decodeQLObjectiveList(raw, path)
	case schema.ShapeRewardList:
		return decodeQLRewardList(raw, path)
	case schema.ShapeRewardEntries:
		return decodeQLRewardEntries(raw, path)
	case schema.ShapeBounds:
		return decodeQLBounds(raw, path)
	}
	return nil, fmt.Errorf("%s: unsupported shape %q", path, shape)
}

func decodeNumber(raw json.RawMessage, path string, shape schema.Shape) (Value, error) {
	var n json.Number
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, fmt.Errorf("%s: expected a number", path)
	}
	if i, err := n.Int64(); err == nil {
		if shape == schema.ShapeFloat {
			return Float(float64(i)), nil
		}
		return Int(i), nil
	}
	f, err := n.Float64()
	if err != nil {
		return nil, fmt.Errorf("%s: %s is not a number", path, n.String())
	}
	if shape != schema.ShapeFloat {
		return nil, fmt.Errorf("%s: %s must be an integer (no fraction)", path, n.String())
	}
	return Float(f), nil
}

func decodeItem(raw json.RawMessage, path string) (*Item, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("%s: expected an item object {\"id\": ..., \"count\": ...}", path)
	}
	idRaw, ok := fields["id"]
	if !ok {
		return nil, fmt.Errorf("%s: item object is missing \"id\"", path)
	}
	var id string
	if err := json.Unmarshal(idRaw, &id); err != nil {
		return nil, fmt.Errorf("%s: item object \"id\" must be a string", path)
	}
	if !validItemID(id) {
		return nil, itemIDError(path, id)
	}
	item := &Item{ID: id}
	if countRaw, ok := fields["count"]; ok {
		var n json.Number
		if err := json.Unmarshal(countRaw, &n); err != nil {
			return nil, fmt.Errorf("%s: item object \"count\" must be a number", path)
		}
		i, err := n.Int64()
		if err != nil {
			return nil, fmt.Errorf("%s: item object \"count\" must be an integer", path)
		}
		item.Count = &i
	}
	// `components` is a valid optional field of the SNBT item object (the
	// pinned reference lists it) but has no JSON-side model yet; name it
	// explicitly so the message is actionable.
	for key := range fields {
		switch key {
		case "id", "count":
		case "components":
			return nil, fmt.Errorf("%s: item object field \"components\" is not supported yet (emit writes id + count only)", path)
		default:
			return nil, fmt.Errorf("%s: unknown item object field %q", path, key)
		}
	}
	return item, nil
}
