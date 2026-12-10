package spec

// Deterministic spec encoding (the decode's inverse): `generate` (M7)
// writes specs, and the scale goldens (§8, §10) re-emit one spec at
// lean/standard/generous and diff the bytes, so Encode must be a pure
// function of the model — never map-iteration order visible, never the
// clock (AGENTS.md #5).
//
// Key order is ENCODING/JSON'S MAP RULE: alphabetical, stable across
// runs and platforms (the same canonical order FTB's own SNBT
// re-serialization uses). Object fields are therefore alphabetical with
// `type` wherever it sorts; the pinned fixture's hand layout is not
// reproduced (see encode_test.go for what is pinned instead: model
// round-trip, determinism, and a golden of the normalized bytes).
// Output is tab-indented like the pinned fixture, with a trailing
// newline.
//
// Values round-trip through the decode shapes: an item ref decoded from
// the string form re-encodes as a string, one decoded from the object
// form keeps its object (and its `count`), so a reviewed spec's forms
// survive scaling and re-emission.

import (
	"bytes"
	"encoding/json"

	"ftb-questgen/internal/schema"
)

// Encode renders sp as spec JSON. The bytes decode back to an equal spec
// (Decode(Encode(sp)) round-trips; see the encode_test property test).
func Encode(sp *Spec) ([]byte, error) {
	doc := encodeSpec(sp)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "\t")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// encodeValue converts one decoded value to its JSON shape.
func encodeValue(v Value) any {
	switch v := v.(type) {
	case String:
		return string(v)
	case Int:
		return int64(v)
	case Float:
		return float64(v)
	case Bool:
		return bool(v)
	case *Item:
		return encodeItem(v)
	case *ItemRef:
		if v.Obj != nil {
			// Object form: keep it (and the count) as authored.
			return encodeItem(v.Obj)
		}
		return v.ID
	case Triple:
		return []int64{v.X, v.Y, v.Z}
	case RawJSON:
		return json.RawMessage(v.Raw)
	}
	return nil
}

func encodeItem(it *Item) map[string]any {
	m := map[string]any{"id": it.ID}
	if it.Count != nil {
		m["count"] = *it.Count
	}
	return m
}

func encodeObject(o *Object) map[string]any {
	m := map[string]any{"type": o.Type}
	for _, f := range o.Fields {
		m[f.Name] = encodeValue(f.Value)
	}
	return m
}

func encodeTable(t *Table) map[string]any {
	m := map[string]any{"name": t.Name}
	if t.Filename != "" {
		m["filename"] = t.Filename
	}
	if t.Title != "" {
		m["title"] = t.Title
	}
	if t.UseTitleSet {
		m["use_title"] = t.UseTitle
	}
	if t.Icon != "" {
		m["icon"] = t.Icon
	}
	if t.LootSize != 0 {
		m["loot_size"] = t.LootSize
	}
	if t.EmptyWeight != 0 {
		m["empty_weight"] = t.EmptyWeight
	}
	rewards := make([]any, 0, len(t.Rewards))
	for _, r := range t.Rewards {
		rewards = append(rewards, encodeObject(r))
	}
	m["rewards"] = rewards
	return m
}

func encodeQuest(q *Quest) map[string]any {
	m := map[string]any{"id": q.ID}
	if q.Title != "" {
		m["title"] = q.Title
	}
	if q.Subtitle != "" {
		m["subtitle"] = q.Subtitle
	}
	if q.Icon != "" {
		m["icon"] = q.Icon
	}
	if q.Shape != "" {
		m["shape"] = q.Shape
	}
	if q.SizeSet {
		m["size"] = q.Size
	}
	if len(q.Description) > 0 {
		m["description"] = q.Description
	}
	if len(q.Dependencies) > 0 {
		m["dependencies"] = q.Dependencies
	}
	tasks := make([]any, 0, len(q.Tasks))
	for _, t := range q.Tasks {
		tasks = append(tasks, encodeObject(t))
	}
	m["tasks"] = tasks
	if len(q.Rewards) > 0 {
		rewards := make([]any, 0, len(q.Rewards))
		for _, r := range q.Rewards {
			rewards = append(rewards, encodeObject(r))
		}
		m["rewards"] = rewards
	}
	if len(q.Tables) > 0 {
		tables := make([]any, 0, len(q.Tables))
		for _, t := range q.Tables {
			tables = append(tables, encodeTable(t))
		}
		m["tables"] = tables
	}
	return m
}

func encodeChapter(c *Chapter) map[string]any {
	m := map[string]any{"filename": c.Filename}
	if c.NumberSet {
		m["number"] = c.Number
	}
	if c.Title != "" {
		m["title"] = c.Title
	}
	if c.Subtitle != "" {
		m["subtitle"] = c.Subtitle
	}
	if c.GroupTitle != "" {
		m["group_title"] = c.GroupTitle
	}
	if c.Icon != "" {
		m["icon"] = c.Icon
	}
	if c.DefaultShape != "" {
		m["default_quest_shape"] = c.DefaultShape
	}
	if c.HideDepsSet {
		m["hide_dependency_lines"] = c.HideDeps
	}
	quests := make([]any, 0, len(c.Quests))
	for _, q := range c.Quests {
		quests = append(quests, encodeQuest(q))
	}
	m["quests"] = quests
	if len(c.Tables) > 0 {
		tables := make([]any, 0, len(c.Tables))
		for _, t := range c.Tables {
			tables = append(tables, encodeTable(t))
		}
		m["tables"] = tables
	}
	return m
}

func encodeSpec(sp *Spec) map[string]any {
	if sp.Target == schema.TargetQuestlog {
		return encodeQuestlogSpec(sp)
	}
	return encodeFTBSpec(sp)
}

// encodeFTBSpec is the original encoder: the FTB path stays byte-identical
// (the `target` marker is omitted for the default, so existing spec goldens
// do not move).
func encodeFTBSpec(sp *Spec) map[string]any {
	m := map[string]any{}
	if sp.Schema != "" {
		m["schema"] = sp.Schema
	}
	if sp.ModuleSet {
		m["module"] = sp.Module
	}
	if sp.Locale != "" {
		m["locale"] = sp.Locale
	}
	if len(sp.Tables) > 0 {
		tables := make([]any, 0, len(sp.Tables))
		for _, t := range sp.Tables {
			tables = append(tables, encodeTable(t))
		}
		m["tables"] = tables
	}
	chapters := make([]any, 0, len(sp.Chapters))
	for _, c := range sp.Chapters {
		chapters = append(chapters, encodeChapter(c))
	}
	m["chapters"] = chapters
	return m
}

// encodeQuestlogSpec is the Questlog-target inverse of decodeQuestlogSpec.
// It exists so a reviewed/generated questlog spec round-trips through the
// ONE model even before Q3's canonical writer lands; the emitted key set is
// the spec vocabulary, not the game file vocabulary.
func encodeQuestlogSpec(sp *Spec) map[string]any {
	m := map[string]any{"target": string(schema.TargetQuestlog)}
	if sp.Schema != "" {
		m["schema"] = sp.Schema
	}
	chapters := make([]any, 0, len(sp.Chapters))
	for _, c := range sp.Chapters {
		chapters = append(chapters, encodeQuestlogChapter(c))
	}
	m["chapters"] = chapters
	return m
}

func encodeQuestlogChapter(c *Chapter) map[string]any {
	m := map[string]any{"filename": c.Filename}
	if c.NumberSet {
		m["number"] = c.Number
	}
	if c.Title != "" {
		m["name"] = c.Title
	}
	if c.TranslatableSet {
		m["translatable"] = c.Translatable
	}
	if c.Icon != "" {
		m["icon"] = c.Icon
	}
	if c.DefaultChapterSet {
		m["default_chapter"] = c.DefaultChapter
	}
	if c.HiddenSet {
		m["hidden"] = c.Hidden
	}
	if c.HideWhenEmptySet {
		m["hide_when_empty"] = c.HideWhenEmpty
	}
	quests := make([]any, 0, len(c.Quests))
	for _, q := range c.Quests {
		quests = append(quests, encodeQuestlogQuest(q))
	}
	m["quests"] = quests
	return m
}

func encodeQuestlogQuest(q *Quest) map[string]any {
	m := map[string]any{"id": q.ID}
	if q.Title != "" {
		m["title"] = q.Title
	}
	if q.Icon != "" {
		m["icon"] = q.Icon
	}
	if len(q.Description) > 0 {
		m["description"] = q.Description
	}
	if len(q.Dependencies) > 0 {
		m["dependencies"] = q.Dependencies
	}
	objectives := make([]any, 0, len(q.Objectives))
	for _, o := range q.Objectives {
		objectives = append(objectives, encodeObject(o))
	}
	m["objectives"] = objectives
	if len(q.Rewards) > 0 {
		rewards := make([]any, 0, len(q.Rewards))
		for _, r := range q.Rewards {
			rewards = append(rewards, encodeObject(r))
		}
		m["rewards"] = rewards
	}
	if q.SortOrderSet {
		m["sort_order"] = q.SortOrder
	}
	if q.OrderSet {
		m["order"] = q.Order
	}
	if q.HiddenSet {
		m["hidden"] = q.Hidden
	}
	if q.HideWhenCompletedSet {
		m["hide_when_completed"] = q.HideWhenCompleted
	}
	if q.RepeatableSet {
		m["repeatable"] = q.Repeatable
	}
	if q.GlobalSet {
		m["global"] = q.Global
	}
	if q.IncludeInMainSet {
		m["include_in_main"] = q.IncludeInMain
	}
	if q.ToastOnUnlockSet {
		m["toast_on_unlock"] = q.ToastOnUnlock
	}
	if q.ToastOnCompleteSet {
		m["toast_on_complete"] = q.ToastOnComplete
	}
	if q.ShowPopupOnUnlockSet {
		m["show_popup_on_unlock"] = q.ShowPopupOnUnlock
	}
	return m
}
