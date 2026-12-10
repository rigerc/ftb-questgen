// This file carries the M6 rule group (PLAN.md §7 M6): R14–R20, the
// `--kubejs` option and the `--strict` option plumbing.
//
// Each rule mirrors a section of the parity oracle skill/scripts/
// snbt_lint.py (snapshot and canonical copy are identical for R14–R19;
// the canonical copy is the oracle for these rules) and names it in its
// doc comment. Structural semantics read the parsed document model; the
// line numbers come from small lexical indexes over the re-emitted file
// text (byte-identical to the source per the M1 acceptance), the same
// audit-of-finished-text pattern R7/R9/R13 use.
package gates

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/schema"
	"ftb-questgen/internal/snbt"
)

// LintOptions carries the lint-level options (the future CLI flags).
type LintOptions struct {
	// KubeJS is the `--kubejs <dir>` option for R16: the pack's kubejs
	// directory, whose server_scripts/ subtree carries the
	// FTBQuestsEvents.customReward handlers. Empty — or pointing at a
	// directory without server_scripts/ — degrades exactly like the
	// oracle finding no kubejs/server_scripts next to the book: every
	// custom reward warns "cannot fire".
	KubeJS string

	// Strict is the `--strict` option. It does not change the findings;
	// it changes which of them block the exit — see BlockingFindings.
	Strict bool
}

// LintBookWith runs R1–R20 over a loaded book with options.
func LintBookWith(b *book.Book, opts LintOptions) []Finding {
	st := &lintState{book: b, opts: opts}
	st.lint()
	return st.findings
}

// LintDirWith loads a book directory and lints it with options.
func LintDirWith(dir string, opts LintOptions) ([]Finding, error) {
	b, err := book.Load(dir)
	if err != nil {
		return nil, fmt.Errorf("gates: %w", err)
	}
	return LintBookWith(b, opts), nil
}

// -----------------------------------------------------------------------
// R14 — known task/reward types with their required fields.
//
// Unknown-type detection reads internal/schema's registry — the single
// source of truth for the type table (never re-declared here): a `type`
// value registered for either kind is known; anything else is the oracle's
// WARN ("mods may register their own"), which --strict promotes.
//
// The demanded-field sets below mirror the ORACLE's book-level predicate
// (snbt_lint.py REQUIRED_FIELDS / REQUIRED_ANY), which is deliberately
// narrower than the registry's spec-level Required list: kill's `value`,
// stat's `value` and fluid's `amount` default at load; the table-backed
// rewards carry a `table_id` in a finished book (checked by R8), not the
// spec-level `table` name; checkmark, choice, all_table, random, loot,
// toast and custom demand nothing the oracle can see missing.
// testRequiredFieldsPinnedToRegistry pins every field named here to a
// registry field of a same-named type.

// requiredFields returns the fields the oracle demands on a book object of
// the given type, in the oracle's order.
func requiredFields(typ string) []string {
	switch typ {
	case "item":
		return []string{"item"}
	case "kill":
		return []string{"entity"}
	case "advancement":
		return []string{"advancement"}
	case "dimension":
		return []string{"dimension"}
	case "stat":
		return []string{"stat"}
	case "biome":
		return []string{"biome"}
	case "structure":
		return []string{"structure"}
	case "stage":
		return []string{"stage"}
	case "fluid":
		return []string{"fluid"}
	case "energy":
		return []string{"value"}
	case "xp":
		return []string{"xp"}
	case "xp_levels":
		return []string{"xp_levels"}
	case "command":
		return []string{"command"}
	}
	return nil
}

// requiredAny mirrors REQUIRED_ANY: for these types at least one of the
// fields must be present; when none is, the finding names the whole set.
func requiredAny(typ string) []string {
	if typ == "location" {
		return []string{"dimension", "position"}
	}
	return nil
}

// knownTypes caches the registry's type-name set (both kinds; task and
// reward types share one unprefixed namespace, as in the oracle's flat
// KNOWN_TYPES).
func knownTypes() map[string]bool {
	m := map[string]bool{}
	for _, t := range schema.Tasks() {
		m[t.Name] = true
	}
	for _, t := range schema.Rewards() {
		m[t.Name] = true
	}
	return m
}

func (st *lintState) lintKnownTypes() {
	known := knownTypes()
	for _, c := range st.book.Chapters {
		for _, o := range typedObjects(c) {
			if !known[o.typ] {
				st.add(Finding{Rule: R14, Severity: Warn, File: c.Filename, Line: o.line,
					Message: fmt.Sprintf("unknown task/reward type %q — mods may register their own", o.typ)})
				continue // an unknown type has no known required fields
			}
			var missing []string
			for _, f := range requiredFields(o.typ) {
				if _, ok := o.comp.Get(f); !ok {
					missing = append(missing, f)
				}
			}
			if anyOf := requiredAny(o.typ); len(anyOf) > 0 {
				present := false
				for _, f := range anyOf {
					if _, ok := o.comp.Get(f); ok {
						present = true
						break
					}
				}
				if !present {
					missing = append([]string{}, anyOf...)
				}
			}
			if len(missing) > 0 {
				st.add(Finding{Rule: R14, Severity: Hard, File: c.Filename, Line: o.line,
					Message: fmt.Sprintf("task/reward type %q is missing required field(s): %s",
						o.typ, strings.Join(missing, ", "))})
			}
		}
	}
}

// -----------------------------------------------------------------------
// The typed-object collection shared by R14 and R20.

// typedObject is one compound carrying a quoted `type` field.
type typedObject struct {
	comp    *snbt.Compound
	typ     string
	line    int  // 1-based line of the type field; 0 when not resolvable
	inTasks bool // inside a quest's `tasks:` list
}

// typedObjects collects every compound with a quoted `type` field in
// document order — the structural replacement for the oracle's
// type_objects. The line of the type field comes from typeLineIndex over
// the re-emitted chapter text: the document model keeps no offsets, so the
// k-th structural object takes the first unused index entry whose value
// matches (deterministic; both scans are document order for the multi-line
// form every writer uses). Line falls back to 0 for a value the index
// cannot see — e.g. an inline `{ type: "…" }` compound the oracle's line
// regex cannot see either.
func typedObjects(c book.Chapter) []typedObject {
	var objs []typedObject
	collectTyped(c.Doc(), false, false, &objs)
	if len(objs) == 0 {
		return nil
	}
	idx := typeLineIndex(c.Bytes())
	used := make([]bool, len(idx))
	for i := range objs {
		for j := range idx {
			if !used[j] && idx[j].value == objs[i].typ {
				objs[i].line = idx[j].line
				used[j] = true
				break
			}
		}
	}
	return objs
}

// collectTyped walks the document pre-order (like walk), additionally
// tracking whether the current subtree is inside a `tasks:` list — R20's
// task scope — and excluding `images:` subtrees like every rule.
func collectTyped(v snbt.Value, inImages, inTasks bool, out *[]typedObject) {
	switch x := v.(type) {
	case *snbt.Compound:
		if t, ok := quotedField(x, "type"); ok {
			*out = append(*out, typedObject{comp: x, typ: t, inTasks: inTasks})
		}
		for i := range x.Fields {
			f := &x.Fields[i]
			collectTyped(f.Value, inImages || f.Key == "images", inTasks || f.Key == "tasks", out)
		}
	case *snbt.List:
		for i := range x.Items {
			collectTyped(x.Items[i].Value, inImages, inTasks, out)
		}
	}
}

type typeLine struct {
	value string // the text between the first pair of quotes, unescaped
	line  int
}

// typeLineIndex scans chapter text for lines whose first token is a quoted
// `type:` field — the coordinate view of the oracle's TYPE_FIELD regex
// (`^\s*type:\s*"([^"]+)"`). This is a coordinate index for findings, not
// an SNBT parser; the object semantics come from the document model.
func typeLineIndex(text []byte) []typeLine {
	var out []typeLine
	off, lineNo := 0, 0
	for off < len(text) {
		end := off
		for end < len(text) && text[end] != '\n' {
			end++
		}
		lineNo++
		trimmed := strings.TrimLeft(string(text[off:end]), " \t\r")
		if strings.HasPrefix(trimmed, `type:`) {
			rest := strings.TrimLeft(trimmed[len(`type:`):], " \t")
			if len(rest) >= 2 && rest[0] == '"' {
				if close := strings.IndexByte(rest[1:], '"'); close >= 0 {
					out = append(out, typeLine{value: rest[1 : 1+close], line: lineNo})
				}
			}
		}
		off = end + 1
	}
	return out
}

// -----------------------------------------------------------------------
// R15 — data.snbt is well-formed (snbt_lint.py's R15 section).
//
// A lexical audit over the re-emitted data.snbt (book.DataBytes), mirroring
// the oracle's DATA_FIELD line scan exactly: a one-tab-indented
// `key: value` line. Booleans must be true/false, numeric fields must
// parse, progression_mode is a known enum — all hard; an unknown key is
// WARN, because a typo silently uses the default at load. `version` is a
// known key the oracle deliberately does not range-check (it is read, not
// assumed — PLAN.md §11). Trailing comments become trivia in the document
// model but ride the value here, exactly as the oracle's line capture sees
// them.
var (
	dataBooleanFields = map[string]bool{
		"default_consume_items":     true,
		"default_quest_disable_jei": true,
		"default_reward_team":       true,
		"disable_gui":               true,
		"drop_book_on_death":        true,
		"drop_loot_crates":          true,
		"hide_excluded_quests":      true,
		"pause_game":                true,
		"show_lock_icons":           true,
	}
	dataNumberFields = map[string]bool{
		"detection_delay":          true,
		"emergency_items_cooldown": true,
		"grid_scale":               true,
	}
	dataNumberPattern = regexp.MustCompile(`^-?\d+(?:\.\d+)?[dLf]?$`)
	dataKnownKeys     = map[string]bool{
		"default_consume_items":     true,
		"default_quest_disable_jei": true,
		"default_reward_team":       true,
		"disable_gui":               true,
		"drop_book_on_death":        true,
		"drop_loot_crates":          true,
		"hide_excluded_quests":      true,
		"pause_game":                true,
		"show_lock_icons":           true,
		"detection_delay":           true,
		"emergency_items_cooldown":  true,
		"grid_scale":                true,
		"progression_mode":          true,
		"version":                   true,
		"default_autoclaim_rewards": true,
		"default_quest_shape":       true,
		"lock_message":              true,
		"loot_crate_no_drop":        true,
	}
)

func (st *lintState) lintDataSchema() {
	text := st.book.DataBytes()
	if text == nil {
		return
	}
	off, lineNo := 0, 0
	for off < len(text) {
		end := off
		for end < len(text) && text[end] != '\n' {
			end++
		}
		lineNo++
		if key, value, ok := dataFieldLine(text[off:end]); ok {
			st.checkDataField(key, value, lineNo)
		}
		off = end + 1
	}
}

// dataFieldLine mirrors DATA_FIELD (`^\t([A-Za-z0-9_]+):[ \t]*(.*)$`):
// exactly one tab of indent, an identifier key, a colon, then the raw
// remainder (right-trimmed of \r; the oracle strips whitespace too).
func dataFieldLine(line []byte) (key, value string, ok bool) {
	s := string(line)
	if !strings.HasPrefix(s, "\t") {
		return "", "", false
	}
	s = strings.TrimRight(s[1:], "\r")
	end := 0
	for end < len(s) && isDataKeyByte(s[end]) {
		end++
	}
	if end == 0 || end >= len(s) || s[end] != ':' {
		return "", "", false
	}
	value = strings.TrimSpace(s[end+1:])
	return s[:end], value, true
}

func isDataKeyByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_'
}

// -----------------------------------------------------------------------
// R16 — custom rewards ↔ KubeJS customReward handlers (snbt_lint.py's R16
// section, WARN).
//
// Every `type: "custom"` reward needs an FTBQuestsEvents.customReward()
// handler in kubejs/server_scripts — NOT FTBQuestsKubeJSEvents (that event
// does not exist) — and every handler id should exist in the book. The
// handler binds by id as its first argument.
//
// KubeJS resolution: the oracle walks up from the book dir looking for
// kubejs/server_scripts; the Go gate takes the directory explicitly (the
// lint entry point's --kubejs option, LintOptions.KubeJS) and degrades the
// same way offline when it is absent: every custom reward warns "cannot
// fire".
//
// Documented divergence (verified on the r16 fixture, 2026-12-10): the
// oracle's known-id set for the handler check is objects + chapter ids
// only, so it flags a handler bound to a custom reward that IS in the
// book — collect_ids classifies the reward task-like and drops its id
// from the set. That contradicts the rule's own docstring ("every handler
// id should exist in the book" — a bound custom reward's id does exist),
// so the ids this rule itself collects are known here. Task ids stay
// unknown exactly as the oracle sees them: a handler pointing at a quest,
// chapter or custom reward in the book passes; anything else warns.
var (
	customRewardHandlerPattern = regexp.MustCompile(`[Cc]ustom[Rr]eward\s*\(\s*["']([0-9A-Fa-f]{16})["']`)
	// KUBEJS_WRONG_EVENT: an event name that does not exist.
	wrongKubeJSEvent = "FTBQuestsKubeJSEvents.customReward"
)

// scriptFile is one *.js under <kubejs>/server_scripts.
type scriptFile struct {
	name string // base name — the label the oracle prints
	text string
}

// kubeJSScripts resolves LintOptions.KubeJS: <dir>/server_scripts walked
// for .js files in lexical path order. nil when the option is empty or the
// directory does not exist — the oracle's "no kubejs/server_scripts" state.
func kubeJSScripts(dir string) []scriptFile {
	if dir == "" {
		return nil
	}
	root := filepath.Join(dir, "server_scripts")
	var out []scriptFile
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.EqualFold(filepath.Ext(d.Name()), ".js") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out = append(out, scriptFile{name: filepath.Base(path), text: string(data)})
		return nil
	})
	if err != nil {
		return nil // unreadable/missing scripts dir: degrade like the oracle
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func (st *lintState) lintKubeJS() {
	scripts := kubeJSScripts(st.opts.KubeJS)

	// custom reward ids per chapter (structural: the oracle's line scan +
	// object span + first id above the type line is the same set for the
	// multi-line form every writer uses).
	customByChapter := map[string][]string{}
	for _, c := range st.book.Chapters {
		var ids []string
		walk(c.Doc(), false, func(comp *snbt.Compound, _ bool) {
			if t, ok := quotedField(comp, "type"); ok && t == "custom" {
				if id, ok := quotedField(comp, "id"); ok {
					ids = append(ids, id)
				}
			}
		})
		if len(ids) > 0 {
			customByChapter[c.Filename] = sortedUnique(ids)
		}
	}

	bound := map[string]string{} // handler id (upper) -> script base name
	for _, s := range scripts {
		for _, m := range customRewardHandlerPattern.FindAllStringSubmatch(s.text, -1) {
			bound[strings.ToUpper(m[1])] = s.name
		}
		if strings.Contains(s.text, wrongKubeJSEvent) {
			st.add(Finding{Rule: R16, Severity: Warn, File: s.name,
				Message: wrongKubeJSEvent + " does not exist — the event is FTBQuestsEvents.customReward"})
		}
	}

	for _, file := range sortedKeys(customByChapter) {
		for _, cid := range customByChapter[file] {
			if scripts == nil {
				st.add(Finding{Rule: R16, Severity: Warn, File: file,
					Message:  fmt.Sprintf("custom reward %s cannot fire — no kubejs/server_scripts found next to the book", cid),
					Subjects: []string{cid}})
			} else if _, ok := bound[cid]; !ok {
				st.add(Finding{Rule: R16, Severity: Warn, File: file,
					Message:  fmt.Sprintf("custom reward %s has no FTBQuestsEvents.customReward() handler in kubejs/server_scripts", cid),
					Subjects: []string{cid}})
			}
		}
	}

	// handler ids must exist in the book: objects, chapters, and the custom
	// rewards this rule collected (see the divergence note above).
	known := map[string]bool{}
	for id := range st.objIDs {
		known[id] = true
	}
	for id := range st.chapterIDs {
		known[id] = true
	}
	for file := range customByChapter {
		for _, cid := range customByChapter[file] {
			known[cid] = true
		}
	}
	for _, cid := range sortedKeys(bound) {
		if !known[cid] {
			st.add(Finding{Rule: R16, Severity: Warn, File: bound[cid],
				Message:  fmt.Sprintf("customReward handler targets %s, which is not in the book", cid),
				Subjects: []string{cid}})
		}
	}
}

// -----------------------------------------------------------------------
// R17 — valid color codes in lang (snbt_lint.py's R17 section, WARN).
//
// An `&` followed by an alphanumeric that is not a valid code (&0-&f,
// &k-&o, &r) renders literally in the player's tooltip. The oracle checks
// lang text only; the §1.7 candidates (an unescaped `&` before whitespace
// or an alphanumeric in display fields, and `{` opening a substitution)
// are NOT settled and stay unimplemented here.
//
// The File label is the oracle's literal "lang/*.snbt"; the line is the
// position in the concatenated lang text (each file + "\n", locale byte
// order), which drifts by earlier files' lengths once a book has more than
// one locale — the same documented caveat as R13's lang lines.
var (
	colorCodePattern = regexp.MustCompile(`&([0-9A-Za-z])`)
	validColorCodes  = "0123456789abcdefklmnor"
)

func (st *lintState) lintColorCodes() {
	if len(st.book.Lang) == 0 {
		return
	}
	var text strings.Builder
	for _, lf := range st.book.Lang {
		text.Write(lf.Bytes())
		text.WriteByte('\n')
	}
	full := text.String()
	for _, loc := range colorCodePattern.FindAllStringSubmatchIndex(full, -1) {
		code := full[loc[2]:loc[3]]
		if c := strings.ToLower(code); c != "" && strings.IndexByte(validColorCodes, c[0]) >= 0 {
			continue
		}
		st.add(Finding{Rule: R17, Severity: Warn, File: "lang/*.snbt",
			Line:    lineAt([]byte(full), loc[0]),
			Message: fmt.Sprintf("invalid color code &%s — renders literally in the tooltip", code)})
	}
}

// -----------------------------------------------------------------------
// R18 — every chapter group has a title (snbt_lint.py's R18 section, hard).
//
// R11 checks the group id exists; without a title the group header renders
// blank in the sidebar. The oracle checks the chapter_group.<id>.title
// lang key, skipping FTB's default group.
//
// One documented delta: the oracle has no style concept, so it also fires
// on inline-style books whose groups carry their (non-blank) title in
// chapter_groups.snbt — where a lang key would be wrong for the style.
// Here an inline-style group passes when its inline title is non-blank
// once color codes are stripped (the R3 blank rule), and still flags when
// it is missing or blank. Lang-style books mirror the oracle exactly.
func (st *lintState) lintGroupTitles() {
	st.collectGroups()
	langKeys := st.langKeySet()
	inline := st.book.Style() == book.StyleInline
	for _, gid := range sortedKeys(st.groups) {
		if gid == "0000000000000000" {
			continue // FTB's default group, never titled
		}
		if langKeys["chapter_group."+gid+".title"] {
			continue
		}
		if inline && st.groupInlineTitled(gid) {
			continue // the title exists — inline, where this style keeps it
		}
		msg := fmt.Sprintf("group %s has no chapter_group.%s.title in lang — the group header renders blank", gid, gid)
		if inline {
			msg = fmt.Sprintf("group %s has no title — the group header renders blank", gid)
		}
		st.add(Finding{Rule: R18, Severity: Hard, File: "chapter_groups.snbt",
			Message: msg, Subjects: []string{gid}})
	}
}

// groupInlineTitled reports whether the group entry with the given id
// carries a non-blank inline title.
func (st *lintState) groupInlineTitled(gid string) bool {
	for _, g := range st.book.Groups {
		if g.ID() != gid {
			continue
		}
		title, ok := quotedField(g.Doc(), "title")
		if !ok {
			return false
		}
		return strings.TrimSpace(stripColorCodes(title)) != ""
	}
	return false
}

// -----------------------------------------------------------------------
// R19 — crate-named reward tables want a rarity preset word
// (snbt_lint.py's R19 section, WARN).
//
// FTB auto-configures a loot crate's rarity styling when the table name
// carries common/uncommon/rare/epic/legendary; a crate-named table
// (crate/loot in the file name) without one gets default styling. The
// check is on the file name, exactly as the oracle sees it.
var rarityWords = []string{"common", "uncommon", "rare", "epic", "legendary"}

func (st *lintState) lintCrateNames() {
	for _, t := range st.book.Tables {
		stem := strings.TrimSuffix(t.Filename, ".snbt")
		lower := strings.ToLower(stem)
		if !strings.Contains(lower, "crate") && !strings.Contains(lower, "loot") {
			continue
		}
		rarity := false
		for _, w := range rarityWords {
			if strings.Contains(lower, w) {
				rarity = true
				break
			}
		}
		if rarity {
			continue
		}
		st.add(Finding{Rule: R19, Severity: Warn, File: "reward_tables/" + t.Filename,
			Message: "crate-named table without a rarity preset word (common/uncommon/rare/epic/legendary) — no auto loot-crate styling"})
	}
}

// -----------------------------------------------------------------------
// R20 — task types that fail silently (ported from FUQ validate.py via
// the canonical skill, server-verified; snbt_lint.py's R20 section).
//
// `stage` is HARD: FTB accepts the task, silently rewrites it to
// `type: "custom"`, and the quest can never be completed — the book loads,
// the quest count is right, nothing errors. `location` is WARN: it works
// but pins the quest to fixed coordinates in one world.
//
// Task-scoped (the FUQ origin checks quest.tasks only): a `stage` REWARD
// is a documented reward type (testdata/references/tasks-and-rewards.md,
// "Stage Reward") that the emitter legitimately writes, and the oracle's
// line-based type_objects cannot tell tasks from rewards. Divergence from
// the oracle recorded here and pinned by TestR20StageRewardIsLegal.
var silentTaskTypes = map[string]Severity{
	"stage":    Hard,
	"location": Warn,
}

func (st *lintState) lintSilentTasks() {
	for _, c := range st.book.Chapters {
		for _, o := range typedObjects(c) {
			if !o.inTasks {
				continue
			}
			sev, ok := silentTaskTypes[o.typ]
			if !ok {
				continue
			}
			if sev == Hard {
				st.add(Finding{Rule: R20, Severity: Hard, File: c.Filename, Line: o.line,
					Message: fmt.Sprintf("task type %q — FTB silently rewrites it to \"custom\" and the quest can never be completed", o.typ)})
			} else {
				st.add(Finding{Rule: R20, Severity: Warn, File: c.Filename, Line: o.line,
					Message: fmt.Sprintf("task type %q pins the quest to fixed coordinates in one world", o.typ)})
			}
		}
	}
}

// sortedUnique sorts and de-duplicates in place.
func sortedUnique(in []string) []string {
	sort.Strings(in)
	out := in[:0]
	var prev string
	for i, s := range in {
		if i == 0 || s != prev {
			out = append(out, s)
		}
		prev = s
	}
	return out
}

func (st *lintState) checkDataField(key, value string, lineNo int) {
	switch {
	case dataBooleanFields[key] && value != "true" && value != "false":
		st.add(Finding{Rule: R15, Severity: Hard, File: "data.snbt", Line: lineNo,
			Message: fmt.Sprintf("%s must be true/false, got %q", key, value)})
	case dataNumberFields[key] && !dataNumberPattern.MatchString(value):
		st.add(Finding{Rule: R15, Severity: Hard, File: "data.snbt", Line: lineNo,
			Message: fmt.Sprintf("%s must be numeric, got %q", key, value)})
	case key == "progression_mode" && strings.Trim(value, `"`) != "linear" && strings.Trim(value, `"`) != "flexible":
		st.add(Finding{Rule: R15, Severity: Hard, File: "data.snbt", Line: lineNo,
			Message: fmt.Sprintf("%s %s is not one of [\"flexible\", \"linear\"]", key, value)})
	case !dataKnownKeys[key]:
		st.add(Finding{Rule: R15, Severity: Warn, File: "data.snbt", Line: lineNo,
			Message: fmt.Sprintf("unknown key %q — a typo silently uses the default at load", key)})
	}
}
