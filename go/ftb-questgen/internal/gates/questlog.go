package gates

// Questlog gates QL1–QL10 (QUESTLOG-PLAN.md §5, §6 Q5).
//
// `lint --target questlog <staging-dir>` reads the tree the emitter writes —
// `chapters/<stem>.json` and `quests/<chapter>/<quest>.json` — and checks the
// things Questlog itself will not: file/id agreement, schema conformance,
// reference resolution, item ids, progression cycles and reachability, and a
// handful of authoring misfeatures that are silent no-ops or footguns in the
// mod.
//
// Division of labour, as designed in QUESTLOG-PLAN §5:
//
//   - QL2 delegates to the pinned draft-2020-12 schemas in schemas/questlog/
//     (embedded via package schemas/questlog), compiled once per process with
//     github.com/santhosh-tekuri/jsonschema/v6. The library's structured
//     ValidationError tree becomes findings with JSON-pointer provenance, so
//     a message names the exact field instead of a regex over text. While QL2
//     delegates, the schema and internal/schema cannot drift: the schema is
//     the authority for output conformance, and the registry reference test
//     (internal/schema/questlog_reference_test.go) pins the other side.
//   - Everything else is hand-rolled here because it needs cross-file state
//     (chapter references, the requirement graph, the item manifest) that no
//     per-file schema can express. QL5/QL6 reuse internal/progression rather
//     than re-implementing graph rules.
//
// Offline: the schema loader serves only the embedded documents. It never
// falls back to the filesystem or the network; a document asking for any
// other URL fails compilation. TestQuestlogSchemaCompileIsOffline pins this.
//
// Severities follow the plan table: QL5/QL6 are hard (a cycle is unwinnable
// and Questlog does not warn), QL8 is WARN (deterministic output still
// holds), QL4 is WARN (an item manifest is a proxy for the registry, the same
// trust model as the FTB side — §8), QL9's TODO token is WARN exactly as R9's
// TODO half.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	qlschemas "ftb-questgen/schemas/questlog"

	"ftb-questgen/internal/pack"
	"ftb-questgen/internal/progression"
)

// The Questlog gate ids. They deliberately do not extend the R-series: the
// R-gates stay FTB-only (QUESTLOG-PLAN §1 "Lint").
const (
	QL1  Rule = "QL1"  // file/id sanity: path charset, case collisions, chapter refs
	QL2  Rule = "QL2"  // schema conformance (the pinned schemas/questlog documents)
	QL3  Rule = "QL3"  // quest_complete and rich-text quest links resolve
	QL4  Rule = "QL4"  // item ids exist in the pack manifest (WARN; skipped without one)
	QL5  Rule = "QL5"  // quest_complete requirement graph is acyclic
	QL6  Rule = "QL6"  // every quest is reachable from a cycle-free root
	QL7  Rule = "QL7"  // required_amount is an integer >= 1 when authored
	QL8  Rule = "QL8"  // duplicate (chapter, sort_order) / titles in a chapter (WARN)
	QL9  Rule = "QL9"  // TODO: prose residue in a text field (WARN)
	QL10 Rule = "QL10" // reward command sanity: /-prefix, @e selectors
)

// QuestlogOptions are the `lint --target questlog` knobs.
type QuestlogOptions struct {
	// Items is QL4's item manifest (`pack manifest build`). Empty means no
	// manifest: QL4 reports itself skipped instead of guessing, exactly as
	// the FTB spec check states which item source ran (§8).
	Items string

	// Loose swaps quest.json's `unevaluatedProperties: false` for a
	// permissive root, for third-party files the pinned schema predates
	// (schemas/questlog/README.md, "Loose mode").
	Loose bool

	// AllowAtE permits `@e` selectors in `questlog:command` rewards. The
	// default reports them: Questlog runs commands as the player, so a
	// broad selector hits everything standing nearby.
	AllowAtE bool
}

// LintQuestlogDir lints one Questlog staging directory (quests/ + chapters/).
func LintQuestlogDir(dir string, opts QuestlogOptions) ([]Finding, error) {
	schemas, err := questlogSchemas(opts.Loose)
	if err != nil {
		return nil, fmt.Errorf("gates: questlog schemas: %w", err)
	}
	if info, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("gates: %w", err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("gates: %s is not a directory", dir)
	}

	st := &qlState{dir: dir, opts: opts, schemas: schemas}
	st.load()
	st.lintFiles()
	st.lintCrossFile()
	return st.findings, nil
}

// -----------------------------------------------------------------------
// Loading and per-file checks.

type qlFile struct {
	rel  string // forward-slash path relative to dir, e.g. "quests/core/a.json"
	id   string // "questlog:core/a" (the file path is the id, §3)
	doc  map[string]any
	data []byte
	ok   bool // parsed; false means the parse finding already exists
}

type qlState struct {
	dir     string
	opts    QuestlogOptions
	schemas map[string]*jsonschema.Schema

	findings []Finding
	chapters []*qlFile
	quests   []*qlFile
}

// add mirrors lintState.add's subject normalization (sorted, distinct).
func (st *qlState) add(f Finding) {
	if len(f.Subjects) > 0 {
		seen := map[string]bool{}
		var uniq []string
		for _, s := range f.Subjects {
			if !seen[s] {
				seen[s] = true
				uniq = append(uniq, s)
			}
		}
		sort.Strings(uniq)
		f.Subjects = uniq
	}
	st.findings = append(st.findings, f)
}

// addAt adds a finding whose message names the JSON pointer it concerns.
// The shared Finding type stays unchanged (the FTB text and --json formats
// are pinned), so provenance rides in the message, which is what both
// surfaces show.
func (st *qlState) addAt(f Finding, ptr, msg string) {
	if ptr != "" {
		msg += " (at " + ptr + ")"
	}
	f.Message = msg
	st.add(f)
}

// qlListJSON returns the .json files under root, relative to root, in byte
// order (AGENTS.md #5: no map iteration shapes output).
func qlListJSON(root string) ([]string, error) {
	var rels []string
	if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.EqualFold(filepath.Ext(d.Name()), ".json") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rels = append(rels, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(rels)
	return rels, nil
}

func (st *qlState) load() {
	for _, group := range []struct {
		subdir string
		prefix string
		dst    *[]*qlFile
	}{
		{"chapters", "chapters/", &st.chapters},
		{"quests", "quests/", &st.quests},
	} {
		root := filepath.Join(st.dir, group.subdir)
		rels, err := qlListJSON(root)
		if err != nil {
			st.add(Finding{Severity: Hard,
				Message: fmt.Sprintf("cannot read %s: %v", group.subdir, err)})
			continue
		}
		for _, rel := range rels {
			path := filepath.Join(root, filepath.FromSlash(rel))
			f := &qlFile{rel: group.prefix + rel, id: "questlog:" + strings.TrimSuffix(rel, filepath.Ext(rel))}
			data, err := os.ReadFile(path)
			if err != nil {
				st.add(Finding{Severity: Hard, File: f.rel,
					Message: fmt.Sprintf("cannot read file: %v", err)})
				*group.dst = append(*group.dst, f)
				continue
			}
			f.data = data
			doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
			if err != nil {
				st.add(Finding{Severity: Hard, File: f.rel,
					Message: fmt.Sprintf("invalid JSON: %v", err)})
				*group.dst = append(*group.dst, f)
				continue
			}
			m, ok := doc.(map[string]any)
			if !ok {
				st.add(Finding{Severity: Hard, File: f.rel,
					Message: "top-level JSON value is not an object"})
				*group.dst = append(*group.dst, f)
				continue
			}
			f.doc, f.ok = m, true
			*group.dst = append(*group.dst, f)
		}
	}
}

// lintFiles is the per-file pass: QL1 path sanity, QL2 schema conformance,
// then the authoring checks that need only the document (QL7, QL9, QL10).
func (st *qlState) lintFiles() {
	for _, f := range st.chapters {
		st.lintFilePath(f)
		if !f.ok {
			continue
		}
		st.checkSchema(f, "chapter")
		st.lintTexts(f)
	}
	for _, f := range st.quests {
		st.lintFilePath(f)
		if !f.ok {
			continue
		}
		st.checkSchema(f, "quest")
		st.walkObjectives(f, func(obj map[string]any, ptr []string) { st.checkRequiredAmount(f, ptr, obj) })
		st.walkRewards(f, func(rew map[string]any, ptr []string) { st.checkRewardCommand(f, ptr, rew) })
		st.lintTexts(f)
	}
}

// lintFilePath is QL1's per-file half: the file path is the id, so it must be
// a clean lowercase relative path and must not still carry a `.json`
// extension after the one the loader strips.
func (st *qlState) lintFilePath(f *qlFile) {
	kindName := "quest"
	if strings.HasPrefix(f.rel, "chapters/") {
		kindName = "chapter"
	}
	rel := strings.TrimPrefix(f.rel, kindName+"s/")
	if bad, ok := qlPathViolation(rel); !ok {
		st.add(Finding{Rule: QL1, Severity: Hard, File: f.rel,
			Message: fmt.Sprintf("%s file path %q is not a clean [a-z0-9_./-] relative path (%s)", kindName, f.rel, bad)})
	}
	idPath := strings.TrimSuffix(rel, filepath.Ext(rel))
	if strings.HasSuffix(idPath, ".json") || strings.Contains(filepath.Base(idPath), ".json") {
		st.add(Finding{Rule: QL1, Severity: Hard, File: f.rel,
			Message: fmt.Sprintf("%s file %q leaves \".json\" in the id %q — the file path is the id", kindName, f.rel, f.id)})
	}
}

// qlPathViolation reports the first reason p is not a clean relative path.
func qlPathViolation(p string) (reason string, ok bool) {
	if p == "" {
		return "empty path", false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Sprintf("segment %q is not allowed", seg), false
		}
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("_./-", c) >= 0 {
			continue
		}
		return fmt.Sprintf("found %q", string(c)), false
	}
	return "", true
}

// checkSchema is QL2: validate one document against its compiled schema and
// turn every leaf of the validation cause tree into a finding.
func (st *qlState) checkSchema(f *qlFile, kindName string) {
	sch := st.schemas[kindName]
	if sch == nil {
		st.add(Finding{Rule: QL2, Severity: Hard, File: f.rel,
			Message: "internal: no compiled schema for " + kindName})
		return
	}
	err := sch.Validate(f.doc)
	if err == nil {
		return
	}
	var verr *jsonschema.ValidationError
	if !errors.As(err, &verr) {
		st.add(Finding{Rule: QL2, Severity: Hard, File: f.rel,
			Message: fmt.Sprintf("schema validation failed: %v", err)})
		return
	}
	for _, leaf := range qlFlatten(verr) {
		st.addAt(Finding{Rule: QL2, Severity: Hard, File: f.rel}, leaf.ptr, leaf.msg)
	}
}

// -----------------------------------------------------------------------
// QL2 error-tree flattening.
//
// The library's tree is exact but redundant for a lint: an `anyOf` over the
// 29 objective types reports every branch. The rules below keep the tree
// readable and deterministic:
//
//   - Schema/Group/Reference wrappers are transparent.
//   - A combinator drops branches whose `type` discriminator failed (the
//     pattern error is located at <instance>/type) and keeps the branch that
//     actually matched, choosing by deepest error then fewest leaves.
//   - When every branch rejected the type, one finding says so at the
//     combinator location instead of 29 pattern messages.
//   - Identical leaves are de-duplicated, and a `false schema` leaf is dropped
//     when another message already explains the same pointer (the library
//     reports the sibling `unevaluatedProperties` on top of the real error).

type qlSchemaLeaf struct {
	ptr  string // JSON pointer, "" for the document root
	kind string // ErrorKind family, for de-duplication
	msg  string
}

func qlFlatten(verr *jsonschema.ValidationError) []qlSchemaLeaf {
	var out []qlSchemaLeaf
	qlFlattenInto(verr, &out)
	return qlDedupeLeaves(out)
}

func qlFlattenInto(e *jsonschema.ValidationError, out *[]qlSchemaLeaf) {
	switch k := e.ErrorKind.(type) {
	case *kind.Schema, *kind.Group, *kind.Reference:
		for _, c := range e.Causes {
			qlFlattenInto(c, out)
		}
	case *kind.AnyOf:
		qlFlattenCombinator(e, "anyOf", out)
	case *kind.OneOf:
		qlFlattenCombinator(e, "oneOf", out)
	default:
		if len(e.Causes) > 0 {
			for _, c := range e.Causes {
				qlFlattenInto(c, out)
			}
			return
		}
		*out = append(*out, qlSchemaLeaf{
			ptr:  qlPointer(e.InstanceLocation),
			kind: qlKindName(k),
			msg:  qlDescribe(k),
		})
	}
}

func qlFlattenCombinator(e *jsonschema.ValidationError, name string, out *[]qlSchemaLeaf) {
	var candidates []*jsonschema.ValidationError
	for _, c := range e.Causes {
		if !qlTypeDiscriminatorFailed(c, e.InstanceLocation) {
			candidates = append(candidates, c)
		}
	}
	if len(candidates) == 0 {
		*out = append(*out, qlSchemaLeaf{
			ptr:  qlPointer(e.InstanceLocation),
			kind: name,
			msg:  fmt.Sprintf("value does not match any permitted form (%d %s alternatives rejected)", len(e.Causes), name),
		})
		return
	}
	best := candidates[0]
	bestDepth, bestLeaves := qlLeafStats(best)
	for _, c := range candidates[1:] {
		depth, leaves := qlLeafStats(c)
		if depth > bestDepth || (depth == bestDepth && leaves < bestLeaves) {
			best, bestDepth, bestLeaves = c, depth, leaves
		}
	}
	qlFlattenInto(best, out)
}

// qlTypeDiscriminatorFailed reports whether the subtree failed because its
// `type` value did not match the branch's pattern at <base>/type.
func qlTypeDiscriminatorFailed(e *jsonschema.ValidationError, base []string) bool {
	if _, ok := e.ErrorKind.(*kind.Pattern); ok &&
		len(e.InstanceLocation) == len(base)+1 && e.InstanceLocation[len(base)] == "type" {
		match := true
		for i := range base {
			if e.InstanceLocation[i] != base[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	for _, c := range e.Causes {
		if qlTypeDiscriminatorFailed(c, base) {
			return true
		}
	}
	return false
}

// qlLeafStats is the branch-selection score: how deep the error reaches, and
// how many leaf messages it would contribute.
func qlLeafStats(e *jsonschema.ValidationError) (depth, leaves int) {
	depth = len(e.InstanceLocation)
	switch e.ErrorKind.(type) {
	case *kind.Schema, *kind.Group, *kind.Reference:
		for _, c := range e.Causes {
			d, n := qlLeafStats(c)
			if d > depth {
				depth = d
			}
			leaves += n
		}
		return depth, leaves
	}
	if len(e.Causes) == 0 {
		return depth, 1
	}
	for _, c := range e.Causes {
		d, n := qlLeafStats(c)
		if d > depth {
			depth = d
		}
		leaves += n
	}
	return depth, leaves
}

func qlDedupeLeaves(leaves []qlSchemaLeaf) []qlSchemaLeaf {
	hasReal := map[string]bool{}
	for _, l := range leaves {
		if l.kind != "false" {
			hasReal[l.ptr] = true
		}
	}
	seen := map[string]bool{}
	var out []qlSchemaLeaf
	for _, l := range leaves {
		if l.kind == "false" && hasReal[l.ptr] {
			continue
		}
		key := l.ptr + "\x00" + l.msg
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, l)
	}
	return out
}

// qlPointer renders an instance location as a JSON pointer.
func qlPointer(tokens []string) string {
	var b strings.Builder
	for _, t := range tokens {
		b.WriteByte('/')
		t = strings.ReplaceAll(t, "~", "~0")
		t = strings.ReplaceAll(t, "/", "~1")
		b.WriteString(t)
	}
	return b.String()
}

// qlKindName names one ErrorKind family for de-duplication.
func qlKindName(k jsonschema.ErrorKind) string {
	switch k.(type) {
	case *kind.FalseSchema:
		return "false"
	case *kind.Required:
		return "required"
	case *kind.Type:
		return "type"
	case *kind.Pattern:
		return "pattern"
	case *kind.Minimum, *kind.Maximum, *kind.ExclusiveMinimum, *kind.ExclusiveMaximum:
		return "range"
	case *kind.MinLength, *kind.MaxLength:
		return "length"
	case *kind.MinItems, *kind.MaxItems:
		return "items"
	case *kind.MinProperties, *kind.MaxProperties:
		return "properties"
	case *kind.Enum:
		return "enum"
	case *kind.Const:
		return "const"
	case *kind.Not:
		return "not"
	default:
		return fmt.Sprintf("%T", k)
	}
}

// qlDescribe renders an ErrorKind as a finding message: the semantic content
// only, never the schema URL the library's own formatting includes.
func qlDescribe(k jsonschema.ErrorKind) string {
	switch k := k.(type) {
	case *kind.Required:
		if len(k.Missing) == 1 {
			return fmt.Sprintf("missing required field %q", k.Missing[0])
		}
		return "missing required fields " + qlQuoteList(k.Missing)
	case *kind.Type:
		return fmt.Sprintf("must be %s (got %s)", strings.Join(k.Want, " or "), k.Got)
	case *kind.Pattern:
		return fmt.Sprintf("%q does not match pattern %q", k.Got, k.Want)
	case *kind.Minimum:
		return fmt.Sprintf("must be >= %s (got %s)", qlRat(k.Want), qlRat(k.Got))
	case *kind.Maximum:
		return fmt.Sprintf("must be <= %s (got %s)", qlRat(k.Want), qlRat(k.Got))
	case *kind.ExclusiveMinimum:
		return fmt.Sprintf("must be > %s (got %s)", qlRat(k.Want), qlRat(k.Got))
	case *kind.ExclusiveMaximum:
		return fmt.Sprintf("must be < %s (got %s)", qlRat(k.Want), qlRat(k.Got))
	case *kind.MinLength:
		return fmt.Sprintf("must be at least %d character(s) (got %d)", k.Want, k.Got)
	case *kind.MaxLength:
		return fmt.Sprintf("must be at most %d character(s) (got %d)", k.Want, k.Got)
	case *kind.MinItems:
		return fmt.Sprintf("must have at least %d item(s) (got %d)", k.Want, k.Got)
	case *kind.MaxItems:
		return fmt.Sprintf("must have at most %d item(s) (got %d)", k.Want, k.Got)
	case *kind.MinProperties:
		return fmt.Sprintf("must have at least %d field(s) (got %d)", k.Want, k.Got)
	case *kind.MaxProperties:
		return fmt.Sprintf("must have at most %d field(s) (got %d)", k.Want, k.Got)
	case *kind.Enum:
		return "must be one of " + qlQuoteValues(k.Want)
	case *kind.Const:
		return "must be " + qlDisplayValue(k.Want)
	case *kind.FalseSchema:
		return "field is not allowed here"
	case *kind.AdditionalProperties:
		return "unknown field(s) not allowed: " + qlQuoteList(k.Properties)
	case *kind.UniqueItems:
		return fmt.Sprintf("items at index %d and %d are equal", k.Duplicates[0], k.Duplicates[1])
	case *kind.Not:
		return `must not match the nested "not" condition`
	case *kind.AnyOf:
		return "does not match any permitted form (anyOf)"
	case *kind.OneOf:
		return "does not match exactly one permitted form (oneOf)"
	case *kind.InvalidJsonValue:
		return "invalid JSON value"
	}
	return "schema validation failed"
}

func qlRat(r *big.Rat) string {
	if r == nil {
		return "?"
	}
	if r.IsInt() {
		return r.Num().String()
	}
	f, _ := r.Float64()
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func qlQuoteList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = strconv.Quote(s)
	}
	return strings.Join(quoted, ", ")
}

func qlQuoteValues(values []any) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = qlDisplayValue(v)
	}
	return strings.Join(quoted, ", ")
}

func qlDisplayValue(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(data)
}

// -----------------------------------------------------------------------
// Document walkers. Every walk sorts object keys so findings are byte-order
// deterministic even though map iteration is not (AGENTS.md #5).

func qlSortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func qlObject(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func qlArray(v any) ([]any, bool) {
	list, ok := v.([]any)
	return list, ok
}

func qlStringField(m map[string]any, key string) (string, bool) {
	s, ok := m[key].(string)
	return s, ok
}

func qlIntField(m map[string]any, key string) (int64, bool) {
	n, ok := m[key].(json.Number)
	if !ok {
		return 0, false
	}
	v, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return v, true
}

// qlNormalizeType strips the optional `questlog:` prefix the mod accepts
// (QuestObjectiveRegistry.create prepends it), so every comparison sees the
// canonical full id.
func qlNormalizeType(t string) string {
	if strings.Contains(t, ":") {
		return t
	}
	return "questlog:" + t
}

// walkObjectives visits every objective object in a quest: the three
// quest-level arrays and the nested `objectives`/`objective` forms.
func (st *qlState) walkObjectives(f *qlFile, fn func(obj map[string]any, ptr []string)) {
	for _, field := range []string{"requirements", "objectives", "failures"} {
		list, ok := qlArray(f.doc[field])
		if !ok {
			continue
		}
		for i, item := range list {
			qlWalkObjective(item, []string{field, strconv.Itoa(i)}, fn)
		}
	}
}

func qlWalkObjective(v any, ptr []string, fn func(map[string]any, []string)) {
	obj, ok := qlObject(v)
	if !ok {
		return
	}
	fn(obj, ptr)
	if list, ok := qlArray(obj["objectives"]); ok {
		for i, item := range list {
			qlWalkObjective(item, append(ptr, "objectives", strconv.Itoa(i)), fn)
		}
	}
	if child, ok := obj["objective"]; ok {
		qlWalkObjective(child, append(ptr, "objective"), fn)
	}
}

// walkRewards visits every reward object: the quest-level `rewards` array,
// `choice.choices`, and `random.entries[].reward`.
func (st *qlState) walkRewards(f *qlFile, fn func(obj map[string]any, ptr []string)) {
	list, ok := qlArray(f.doc["rewards"])
	if !ok {
		return
	}
	for i, item := range list {
		qlWalkReward(item, []string{"rewards", strconv.Itoa(i)}, fn)
	}
}

func qlWalkReward(v any, ptr []string, fn func(map[string]any, []string)) {
	obj, ok := qlObject(v)
	if !ok {
		return
	}
	fn(obj, ptr)
	if choices, ok := qlArray(obj["choices"]); ok {
		for i, item := range choices {
			qlWalkReward(item, append(ptr, "choices", strconv.Itoa(i)), fn)
		}
	}
	if entries, ok := qlArray(obj["entries"]); ok {
		for i, item := range entries {
			entry, ok := qlObject(item)
			if !ok {
				continue
			}
			qlWalkReward(entry["reward"], append(ptr, "entries", strconv.Itoa(i), "reward"), fn)
		}
	}
}

// qlTextKeys are the fields that render as text in Questlog (documented text
// fields plus the Minecraft text-component key). QL9 and QL3's rich-text link
// scan cover exactly these.
var qlTextKeys = map[string]bool{
	"title":                 true,
	"description":           true,
	"description_completed": true,
	"description_failed":    true,
	"name":                  true,
	"text":                  true,
	"custom_name":           true,
	"back_button_text":      true,
	"collect_button_text":   true,
	"uncollected_text":      true,
	"collected_text":        true,
}

type qlText struct {
	ptr  string
	text string
}

// qlTexts returns every renderable string in one document, in document order.
func qlTexts(doc map[string]any) []qlText {
	var out []qlText
	qlCollectTexts(doc, nil, &out)
	return out
}

func qlCollectTexts(v any, ptr []string, out *[]qlText) {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range qlSortedKeys(x) {
			child := append(append([]string{}, ptr...), k)
			if qlTextKeys[k] {
				qlCollectStrings(x[k], child, out)
				continue
			}
			qlCollectTexts(x[k], child, out)
		}
	case []any:
		for i := range x {
			qlCollectTexts(x[i], append(append([]string{}, ptr...), strconv.Itoa(i)), out)
		}
	}
}

func qlCollectStrings(v any, ptr []string, out *[]qlText) {
	switch x := v.(type) {
	case string:
		*out = append(*out, qlText{ptr: qlPointer(ptr), text: x})
	case []any:
		for i := range x {
			qlCollectStrings(x[i], append(append([]string{}, ptr...), strconv.Itoa(i)), out)
		}
	case map[string]any:
		for _, k := range qlSortedKeys(x) {
			qlCollectStrings(x[k], append(append([]string{}, ptr...), k), out)
		}
	}
}

// -----------------------------------------------------------------------
// QL7 — required_amount >= 1 when authored.
//
// Omitted means 1 at load; that is not a lint error — explicit emission is
// the emitter's concern, and a third-party file may rely on the default.
func (st *qlState) checkRequiredAmount(f *qlFile, ptr []string, obj map[string]any) {
	if _, present := obj["required_amount"]; !present {
		return
	}
	if n, ok := qlIntField(obj, "required_amount"); ok && n >= 1 {
		return
	}
	st.addAt(Finding{Rule: QL7, Severity: Hard, File: f.rel},
		qlPointer(append(append([]string{}, ptr...), "required_amount")),
		fmt.Sprintf("required_amount must be an integer >= 1 (got %s)", qlDisplayValue(obj["required_amount"])))
}

// -----------------------------------------------------------------------
// QL9 — TODO: prose residue, the R9 TODO half with the same token semantics
// and WARN severity (snbt_lint.py's TODO pattern; see lintResidue).
func (st *qlState) lintTexts(f *qlFile) {
	for _, t := range qlTexts(f.doc) {
		for _, loc := range todoPattern.FindAllString(t.text, -1) {
			st.addAt(Finding{Rule: QL9, Severity: Warn, File: f.rel}, t.ptr,
				fmt.Sprintf("TODO prose placeholder %s (rewrite before this reaches players)", loc))
		}
	}
}

// -----------------------------------------------------------------------
// QL10 — reward command sanity.
var qlAtESelector = regexp.MustCompile(`@e([^A-Za-z0-9_]|$)`)

func (st *qlState) checkRewardCommand(f *qlFile, ptr []string, rew map[string]any) {
	typ, ok := qlStringField(rew, "type")
	if !ok || qlNormalizeType(typ) != "questlog:command" {
		return
	}
	command, ok := qlStringField(rew, "command")
	if !ok {
		return // QL2 owns the required field
	}
	where := qlPointer(append(append([]string{}, ptr...), "command"))
	if !strings.HasPrefix(command, "/") {
		st.addAt(Finding{Rule: QL10, Severity: Hard, File: f.rel}, where,
			fmt.Sprintf("command reward must be /-prefixed (got %q)", command))
		return
	}
	if !st.opts.AllowAtE && qlAtESelector.MatchString(command) {
		st.addAt(Finding{Rule: QL10, Severity: Hard, File: f.rel}, where,
			"command uses an @e selector — Questlog runs it as the player, so @e hits every entity nearby; pass --allow-at-e to permit")
	}
}

// -----------------------------------------------------------------------
// Cross-file checks.

func (st *qlState) lintCrossFile() {
	st.lintPathCollisions()
	st.lintChapterRefs()
	st.lintQuestRefs()
	st.lintItems()
	st.lintProgression()
	st.lintDuplicates()
}

// lintPathCollisions is QL1's directory half (AGENTS.md #4): two quest files
// whose paths differ only in case merge into one file on macOS/Windows.
func (st *qlState) lintPathCollisions() {
	seen := map[string]string{}
	for _, f := range st.allFiles() {
		lower := strings.ToLower(f.rel)
		prev, ok := seen[lower]
		if !ok {
			seen[lower] = f.rel
			continue
		}
		if prev != f.rel {
			st.add(Finding{Rule: QL1, Severity: Hard, File: f.rel,
				Message: fmt.Sprintf("path collides case-insensitively with %q", prev)})
		}
	}
}

func (st *qlState) allFiles() []*qlFile {
	out := make([]*qlFile, 0, len(st.chapters)+len(st.quests))
	out = append(out, st.chapters...)
	out = append(out, st.quests...)
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out
}

// lintChapterRefs is QL1's reference half: a quest's `chapter` field must name
// a chapter file. A quest that omits the field belongs to Questlog's implicit
// `questlog:main`, which the mod generates, so only explicit values are
// checked.
func (st *qlState) lintChapterRefs() {
	chapters := map[string]bool{}
	for _, c := range st.chapters {
		chapters[strings.TrimPrefix(c.id, "questlog:")] = true
	}
	for _, f := range st.quests {
		if !f.ok {
			continue
		}
		ref, present := qlStringField(f.doc, "chapter")
		if !present {
			continue
		}
		stem, ok := qlQuestlogPath(ref)
		if !ok {
			st.addAt(Finding{Rule: QL1, Severity: Hard, File: f.rel,
				Subjects: []string{ref}}, "/chapter",
				fmt.Sprintf("chapter %q is not a questlog: chapter id", ref))
			continue
		}
		if !chapters[stem] {
			st.addAt(Finding{Rule: QL1, Severity: Hard, File: f.rel,
				Subjects: []string{ref}}, "/chapter",
				fmt.Sprintf("chapter %q does not resolve to a chapters/ file", ref))
		}
	}
}

// qlQuestlogPath turns `questlog:<path>` into <path>; anything else is not a
// Questlog resource location (the loader always applies the questlog
// namespace, §3).
func qlQuestlogPath(id string) (string, bool) {
	path, ok := strings.CutPrefix(id, "questlog:")
	if !ok || path == "" {
		return "", false
	}
	return path, true
}

// lintQuestRefs is QL3: `quest_complete.quest` values, rich-text
// `[text](quest:<id>)` links and rich-text `[text](image:...)` links are
// validated. A dangling quest target is a HARD error — Questlog silently omits
// the referenced quest rather than reporting a missing reference. A malformed
// image target is a WARN: it is display-only, the quest itself still loads, and
// the reference examples make a typo the likely cause.
//
// Image forms (the `description` rich-text row in
// skill/references/questlog-format.md's Quest Fields table):
//
//	image:<namespace:path>                        hover image
//	image:<namespace:path>:<width>:<height>       static render bounds
//	image:<namespace:path>:<w>:<h>:<frames>:<ms>  animated spritesheet
//
// A `.png` suffix is the reference examples' convention, not a requirement,
// so it is not enforced.
var (
	qlRichTextLinkPattern     = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)
	qlResourceLocationPattern = regexp.MustCompile(`^[a-z0-9_.-]+:[a-z0-9/._-]+$`)
)

func (st *qlState) lintQuestRefs() {
	quests := map[string]bool{}
	for _, q := range st.quests {
		quests[strings.TrimPrefix(q.id, "questlog:")] = true
	}

	for _, f := range st.allFiles() {
		if !f.ok {
			continue
		}
		st.walkObjectivesHere(f, func(obj map[string]any, ptr []string) {
			typ, ok := qlStringField(obj, "type")
			if !ok || qlNormalizeType(typ) != "questlog:quest_complete" {
				return
			}
			target, ok := qlStringField(obj, "quest")
			if !ok {
				return
			}
			if !qlQuestResolves(quests, target) {
				st.addAt(Finding{Rule: QL3, Severity: Hard, File: f.rel,
					Subjects: []string{target}},
					qlPointer(append(append([]string{}, ptr...), "quest")),
					fmt.Sprintf("quest_complete target %q does not resolve to an emitted quest file", target))
			}
		})
		for _, t := range qlTexts(f.doc) {
			for _, m := range qlRichTextLinkPattern.FindAllStringSubmatch(t.text, -1) {
				target := m[1]
				switch {
				case strings.HasPrefix(target, "quest:"):
					ref := strings.TrimPrefix(target, "quest:")
					if !qlQuestResolves(quests, ref) {
						st.addAt(Finding{Rule: QL3, Severity: Hard, File: f.rel,
							Subjects: []string{ref}}, t.ptr,
							fmt.Sprintf("quest link %q does not resolve to an emitted quest file", ref))
					}
				case strings.HasPrefix(target, "image:"):
					if msg := qlImageLinkProblem(target); msg != "" {
						st.addAt(Finding{Rule: QL3, Severity: Warn, File: f.rel,
							Subjects: []string{target}}, t.ptr, msg)
					}
				}
			}
		}
	}
}

// walkObjectivesHere runs the objective walker for a quest file only (a
// chapter document has no objectives).
func (st *qlState) walkObjectivesHere(f *qlFile, fn func(map[string]any, []string)) {
	if strings.HasPrefix(f.rel, "quests/") {
		st.walkObjectives(f, fn)
	}
}

// qlQuestResolves accepts both the canonical `questlog:<path>` id and the
// bare `<path>` a hand-written rich-text link may carry.
func qlQuestResolves(quests map[string]bool, ref string) bool {
	if path, ok := qlQuestlogPath(ref); ok {
		return quests[path]
	}
	return quests[ref]
}

// qlImageLinkProblem returns the reason an `image:` rich-text target is
// malformed, or "" when it is well formed. The first defect wins, so one link
// produces at most one finding (a description with several links reports each
// link once rather than multiplying the findings).
func qlImageLinkProblem(target string) string {
	parts := strings.Split(strings.TrimPrefix(target, "image:"), ":")
	if len(parts) < 2 || !qlResourceLocationPattern.MatchString(parts[0]+":"+parts[1]) {
		return fmt.Sprintf("image link %q is not a valid resource location (want lowercase namespace:path)", target)
	}
	switch len(parts) {
	case 2: // hover image
		return ""
	case 4: // static form: width, height
		return qlImageNumbersProblem(target, parts[2:], "width", "height")
	case 6: // animated form: width, height, frames, frame_time
		return qlImageNumbersProblem(target, parts[2:], "width", "height", "frames", "frame_time")
	default:
		return fmt.Sprintf("image link %q is malformed (want image:<namespace:path>[:width:height[:frames:frame_time]])", target)
	}
}

// qlImageNumbersProblem checks that each trailing image-link segment is a
// positive integer. `frames` is allowed to be 1 (the badge model's default),
// and `frame_time` is milliseconds, so both share the same > 0 rule.
func qlImageNumbersProblem(target string, raw []string, fields ...string) string {
	for i, field := range fields {
		n, err := strconv.ParseInt(raw[i], 10, 64)
		if err != nil || n < 1 {
			return fmt.Sprintf("image link %q %s must be a positive integer (got %q)", target, field, raw[i])
		}
	}
	return ""
}

// lintItems is QL4. Without a manifest it reports the skip (WARN, never an
// error): QL4 is the offline item-id defense, and saying it did not run is
// more honest than either silence or a false pass.
func (st *qlState) lintItems() {
	if st.opts.Items == "" {
		st.add(Finding{Rule: QL4, Severity: Warn,
			Message: "item id check skipped: no item manifest (--items) — QL4 did not run"})
		return
	}
	source, err := pack.KnownItemIDs("", st.opts.Items)
	if err != nil {
		// An explicitly named manifest that cannot be read is fatal; the
		// caller asked for that file by name (same contract as spec check).
		st.add(Finding{Rule: QL4, Severity: Hard,
			Message: fmt.Sprintf("item manifest %s is not readable: %v", st.opts.Items, err)})
		return
	}
	for _, f := range st.allFiles() {
		if !f.ok {
			continue
		}
		reported := map[string]bool{}
		for _, ref := range qlItemRefs(f.doc) {
			if source.IDs[ref.id] || reported[ref.id] {
				continue
			}
			reported[ref.id] = true
			st.addAt(Finding{Rule: QL4, Severity: Warn, File: f.rel,
				Subjects: []string{ref.id}}, ref.ptr,
				fmt.Sprintf("item id %q is not in the pack manifest", ref.id))
		}
	}
}

type qlItemRef struct {
	id  string
	ptr string
}

// qlItemRefs collects every item id a document references: `item` fields
// (bare ids and `{id, ...}` predicate/reward objects) and `icon` fields (bare
// item id, or `{item: ...}`). Tags (`#ns:tag`) are not items and are skipped;
// other registry ids (blocks, entities, loot tables) are QL2's or the game's
// business.
func qlItemRefs(doc map[string]any) []qlItemRef {
	var out []qlItemRef
	qlCollectItemRefs(doc, nil, &out)
	return out
}

func qlCollectItemRefs(v any, ptr []string, out *[]qlItemRef) {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range qlSortedKeys(x) {
			child := append(append([]string{}, ptr...), k)
			switch k {
			case "item":
				qlItemValue(x[k], child, out)
			case "icon":
				qlIconValue(x[k], child, out)
			default:
				qlCollectItemRefs(x[k], child, out)
			}
		}
	case []any:
		for i := range x {
			qlCollectItemRefs(x[i], append(append([]string{}, ptr...), strconv.Itoa(i)), out)
		}
	}
}

func qlItemValue(v any, ptr []string, out *[]qlItemRef) {
	switch x := v.(type) {
	case string:
		qlAddItemRef(x, ptr, out)
	case map[string]any:
		if id, ok := qlStringField(x, "id"); ok {
			qlAddItemRef(id, append(append([]string{}, ptr...), "id"), out)
		}
	}
}

func qlIconValue(v any, ptr []string, out *[]qlItemRef) {
	switch x := v.(type) {
	case string:
		qlAddItemRef(x, ptr, out)
	case map[string]any:
		if item, ok := x["item"]; ok {
			qlItemValue(item, append(append([]string{}, ptr...), "item"), out)
		}
	}
}

func qlAddItemRef(id string, ptr []string, out *[]qlItemRef) {
	if id == "" || strings.HasPrefix(id, "#") {
		return
	}
	*out = append(*out, qlItemRef{id: id, ptr: qlPointer(ptr)})
}

// lintProgression is QL5 and QL6: rebuild the requirement graph from the
// emitted files and reuse internal/progression for cycles and reachability.
// Only `requirements` edges gate availability; a `quest_complete` objective is
// a completion condition (QL3 still resolves it), not an unlock edge.
func (st *qlState) lintProgression() {
	var nodes []string
	deps := map[string][]string{}
	byID := map[string]*qlFile{}
	known := map[string]bool{}
	for _, f := range st.quests {
		nodes = append(nodes, f.id)
		byID[f.id] = f
		known[strings.TrimPrefix(f.id, "questlog:")] = true
		deps[f.id] = nil
	}
	for _, f := range st.quests {
		if !f.ok {
			continue
		}
		list, ok := qlArray(f.doc["requirements"])
		if !ok {
			continue
		}
		for _, item := range list {
			obj, ok := qlObject(item)
			if !ok {
				continue
			}
			typ, ok := qlStringField(obj, "type")
			if !ok || qlNormalizeType(typ) != "questlog:quest_complete" {
				continue
			}
			target, ok := qlStringField(obj, "quest")
			if !ok || !qlQuestResolves(known, target) {
				continue // QL3 already reported the dangling reference
			}
			path, _ := qlQuestlogPath(target)
			if path == "" {
				path = target
			}
			deps[f.id] = append(deps[f.id], "questlog:"+path)
		}
	}

	graph, err := progression.Analyze(nodes, deps)
	if err != nil {
		st.add(Finding{Rule: QL5, Severity: Hard,
			Message: fmt.Sprintf("cannot analyze the quest_complete graph: %v", err)})
		return
	}
	for _, cycle := range progression.FormatCycles(graph.Cycles) {
		st.add(Finding{Rule: QL5, Severity: Hard,
			Message: "quest_complete cycle: " + cycle})
	}
	for _, id := range graph.Unreachable {
		f := byID[id]
		if f == nil || !f.ok || qlUnobtainableOnly(f.doc) {
			continue
		}
		st.add(Finding{Rule: QL6, Severity: Hard, File: f.rel,
			Message: "quest is unreachable from any cycle-free root — no prerequisite chain can complete"})
	}
}

// qlUnobtainableOnly reports whether every top-level objective is
// `questlog:unobtainable`: the quest is completed from outside the game
// (`/questlog progress complete`), so a cyclic requirement chain is a
// deliberate lore gate, not a dead quest (QL6 whitelist).
func qlUnobtainableOnly(doc map[string]any) bool {
	list, ok := qlArray(doc["objectives"])
	if !ok || len(list) == 0 {
		return false
	}
	for _, item := range list {
		obj, ok := qlObject(item)
		if !ok {
			return false
		}
		typ, ok := qlStringField(obj, "type")
		if !ok || qlNormalizeType(typ) != "questlog:unobtainable" {
			return false
		}
	}
	return true
}

// lintDuplicates is QL8: duplicate (chapter, sort_order) pairs and duplicate
// titles inside one chapter. The list order is still deterministic (title,
// then id), so both are WARN.
func (st *qlState) lintDuplicates() {
	orderSeen := map[string]*qlFile{} // <chapter>\x00<sort_order> -> first
	titleSeen := map[string]*qlFile{} // <chapter>\x00<title> -> first
	chapterOf := func(f *qlFile) string {
		if ch, ok := qlStringField(f.doc, "chapter"); ok {
			return ch
		}
		return "questlog:main"
	}
	for _, f := range st.quests {
		if !f.ok {
			continue
		}
		chapter := chapterOf(f)
		_, hasSortOrder := qlIntField(f.doc, "sort_order")
		if n, ok := qlIntField(f.doc, "sort_order"); ok {
			k := chapter + "\x00" + strconv.FormatInt(n, 10)
			if first, ok := orderSeen[k]; ok {
				st.add(Finding{Rule: QL8, Severity: Warn, File: f.rel,
					Message: fmt.Sprintf("sort_order %d collides with %q in chapter %q", n, first.rel, chapter)})
			} else {
				orderSeen[k] = f
			}
		}
		// The deprecated alias (QUESTLOG-PLAN §3; DefinitionUtil still honours
		// it beside sort_order): emit sort_order, the canonical field.
		if !hasSortOrder {
			if _, ok := qlIntField(f.doc, "order"); ok {
				st.add(Finding{Rule: QL8, Severity: Warn, File: f.rel,
					Message: "deprecated order alias with no sort_order (the loader still honours it; emit sort_order)"})
			}
		}
		if title, ok := qlStringField(f.doc, "title"); ok && title != "" {
			k := chapter + "\x00" + title
			if first, ok := titleSeen[k]; ok {
				st.add(Finding{Rule: QL8, Severity: Warn, File: f.rel,
					Message: fmt.Sprintf("title %q is already used by %q in chapter %q", title, first.rel, chapter)})
			} else {
				titleSeen[k] = f
			}
		}
	}
}

// -----------------------------------------------------------------------
// Schema compilation (once per process, strict and loose variants).

var (
	qlStrictOnce sync.Once
	qlStrictSet  map[string]*jsonschema.Schema
	qlStrictErr  error
	qlLooseOnce  sync.Once
	qlLooseSet   map[string]*jsonschema.Schema
	qlLooseErr   error
)

func questlogSchemas(loose bool) (map[string]*jsonschema.Schema, error) {
	if loose {
		qlLooseOnce.Do(func() { qlLooseSet, qlLooseErr = compileQuestlogSchemas(true) })
		return qlLooseSet, qlLooseErr
	}
	qlStrictOnce.Do(func() { qlStrictSet, qlStrictErr = compileQuestlogSchemas(false) })
	return qlStrictSet, qlStrictErr
}

func compileQuestlogSchemas(loose bool) (map[string]*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	c.UseLoader(questlogLoader{loose: loose})
	out := make(map[string]*jsonschema.Schema, 2)
	for _, kind := range []string{"quest", "chapter"} {
		sch, err := c.Compile(qlschemas.Base + kind + ".json")
		if err != nil {
			return nil, fmt.Errorf("compile %s.json: %w", kind, err)
		}
		if sch.DraftVersion != 2020 {
			return nil, fmt.Errorf("%s.json resolved draft %d, want 2020-12", kind, sch.DraftVersion)
		}
		out[kind] = sch
	}
	return out, nil
}

// questlogLoader serves only the embedded schema documents. Any other URL —
// including an `$schema`/`$ref` that resolves to the network — is refused, so
// QL2 can never fetch anything (AGENTS.md "No network"; the offline test pins
// it).
type questlogLoader struct{ loose bool }

func (l questlogLoader) Load(url string) (any, error) {
	name, ok := strings.CutPrefix(url, qlschemas.Base)
	if !ok || name == "" || strings.Contains(name, "/") {
		return nil, fmt.Errorf("questlog schema loader: refusing %q — only the embedded schemas/questlog documents are available offline", url)
	}
	data, err := qlschemas.FS.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("questlog schema loader: %w", err)
	}
	if l.loose && name == "quest.json" {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("questlog schema loader: %s: %w", name, err)
		}
		if m, ok := doc.(map[string]any); ok {
			m["unevaluatedProperties"] = true
		}
		return doc, nil
	}
	return jsonschema.UnmarshalJSON(bytes.NewReader(data))
}
