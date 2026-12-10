package pack

// Jar content scanning — the M7 half of this package (PLAN.md §5, §7 M7
// row, §8): what Detect/Scan only list by filename, ScanContent reads.
//
//   - lang keys: assets/<ns>/lang/en_us.json, on the rules of FUQ's
//     extract_item_ids.py (the manifest reference, §1.7): an item
//     translation key is `item.<ns>.<path>` or `block.<ns>.<path>`, the
//     namespace is DOT-FREE, and the path must be a bare [a-z0-9_]+ token —
//     which is what defuses the dotted-namespace trap
//     (`item.mekanismtools.bronze_shield.black` is a tooltip key, not an
//     item named "black" in a fictional "mekanismtools.bronze_shield"
//     namespace).
//   - recipes: data/<ns>/recipes/**/*.json (the singular `recipe/` dir
//     some mods ship is accepted too, as in the reference). A recipe
//     records its type, its result item (+ count) and its ingredients —
//     item ids AND tags (`#ns:path`), because tags are how "any iron
//     ingot" recipes link the graph.
//   - tags: data/<ns>/tags/item(s)/*.json definitions, members kept for
//     tag resolution in the generator.
//   - nested jars: any META-INF/…/*.jar entry (Fabric's META-INF/jars,
//     Forge's jar-in-jar layouts, the META-INF/*/mod/*.jar pattern) is
//     scanned recursively with recorded provenance, up to a depth bound.
//
// Determinism (AGENTS.md #5): jars are scanned in byte-order of their file
// names, zip entries in byte-order of their archive paths; every collection
// is sorted and de-duplicated; warnings are sorted. Same mods dir ⇒
// byte-identical Content.
//
// Portability (PLAN.md §4): filepath only, no symlinks followed (regular
// files only), everything read directly from the zip readers — nothing is
// materialised to disk. Offline by construction.
//
// Degradation: one unreadable jar or one unreadable JSON entry is a
// warning naming it, never a failed scan; the package-level error is only
// for an unusable mods directory or a case-insensitive jar filename
// collision (the same portable-output hard error Scan enforces).

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// maxNestedDepth bounds jar-in-jar recursion. Real packs nest one level
// (Fabric jars, Forge jar-in-jar); the bound keeps a maliciously nested
// fixture from recursing forever.
const maxNestedDepth = 4

// Content is the jar-content scan of a mods directory. Every slice is
// sorted (byte order) so consumers can iterate without re-sorting; Tags,
// Names and NamespaceSources are maps and must be iterated by sorted key
// (Go maps have no order).
type Content struct {
	// Items is every item id the jars give evidence for: lang translation
	// keys plus every `item:`/`id:` string value inside recipe files (the
	// manifest semantics of extract_item_ids.py — ingredients included, a
	// mod recipe naming minecraft:iron_ingot makes that id known). Sorted,
	// de-duplicated.
	Items []string
	// Names maps item ids to en_us display names from `item.*`/`block.*`
	// lang keys. An `item.*` key beats a `block.*` key for the same id;
	// within one key kind, the first jar in scan order wins. Ids without a
	// lang key are absent (callers fall back to prettifying the path).
	Names map[string]string
	// Recipes lists every recipe found, sorted by (Result, Type, File,
	// Jar) — "registry-name byte order": the result item id leads.
	Recipes []Recipe
	// Tags maps tag ids (`ns:path`) to their member tokens, sorted and
	// de-duplicated. A member equal to another tag's id is a nested tag
	// reference; the generator follows those.
	Tags map[string][]string
	// NamespaceSources maps each namespace seen to the first jar (scan
	// order) that contributed content for it — the manifest's `from_jar`
	// provenance, kept so manifest output can name where an item
	// namespace came from without re-scanning.
	NamespaceSources map[string]string
	// Namespaces lists every namespace with data- or asset-side content
	// (the `data/<ns>/…` and `assets/<ns>/…` roots seen), sorted. The
	// generator uses it to decide whether a mod-gated recipe applies.
	Namespaces []string
	// Jars records every jar scanned, sorted by Name (scan order is that
	// order, so appending is already sorted). Outer jars carry Path;
	// nested jars carry NestedIn instead.
	Jars []JarRecord
	// Warnings lists every per-file problem that did not stop the scan,
	// sorted and de-duplicated, each "<jar or jar!entry>: <what>".
	Warnings []string
}

// JarRecord is one scanned jar (outer or nested).
type JarRecord struct {
	// Name is the jar's provenance key: the file name for an outer jar,
	// "<outer>!<archive path>" for a nested one.
	Name string
	// Path is the on-disk file for an outer jar; "" for a nested jar.
	Path string
	// NestedIn is the outer jar's Name for a nested jar; "" otherwise.
	NestedIn string
	// Counts of what the jar contributed (its own entries only, not
	// nested jars').
	LangFiles   int
	RecipeFiles int
	TagFiles    int
}

// Recipe is one datapack recipe read from a jar.
type Recipe struct {
	// Jar is the provenance key of the jar the recipe came from (see
	// JarRecord.Name — a nested jar's provenance includes its outer).
	Jar string
	// File is the recipe's path inside the jar.
	File string
	// Namespace is the data-side namespace of the recipe's path (the
	// `<ns>` of data/<ns>/recipes/…) — the mod the recipe ships with.
	Namespace string
	// Type is the recipe's `type` value (e.g. "minecraft:crafting_shaped",
	// "minecraft:smelting"); "" when the file carries none.
	Type string
	// Result is the result item id ("ns:path"); "" when none is found.
	Result string
	// ResultCount is the result's item count; 0 means "1".
	ResultCount int64
	// Ingredients are the input tokens, sorted and de-duplicated: item
	// ids, and tags as "#ns:path".
	Ingredients []string
	// GatedBy lists the mods the recipe's condition blocks require
	// (neoforge/forge `mod_loaded`, negated conditions ignored) — FUQ's
	// required_mods rule. A recipe gated on a mod that has no content in
	// the scan only exists for packs that have that mod; the generator
	// drops those (warning) instead of building quests for recipes the
	// installed pack does not apply.
	GatedBy []string
}

// The archive-path patterns, ported from FUQ tools/extract_item_ids.py and
// tools/derive_chapter.py (the pinned references; PLAN.md §0 — behavior,
// never code). The lang path is en_us only: other locales restate the same
// ids and would only add noise; a mod shipping no en_us.json warns.
var (
	langPathRe   = regexp.MustCompile(`^assets/([a-z0-9_.\-]+)/lang/en_us\.json$`)
	recipePathRe = regexp.MustCompile(`^data/([a-z0-9_.\-]+)/recipes?/.+\.json$`)
	tagPathRe    = regexp.MustCompile(`^data/([a-z0-9_.\-]+)/tags/items?/(.+)\.json$`)
	// entryKeyRe is FUQ's ENTRY_KEY: `item.<ns>.<path>` / `block.<ns>.<path>`
	// with a DOT-FREE namespace. Together with validPathRe on the captured
	// path this defuses the dotted-namespace trap: the greedy match cannot
	// invent a dotted namespace because the group forbids dots, and a path
	// carrying one (a tooltip or subtitle key) fails validPathRe.
	entryKeyRe  = regexp.MustCompile(`^(?:item|block)\.([a-z0-9_\-]+)\.(.+)$`)
	validPathRe = regexp.MustCompile(`^[a-z0-9_]+$`)
)

// ScanContent reads every jar in a mods directory and returns the pack's
// item/recipe/tag knowledge. It is offline, deterministic and degrading:
// unreadable jars and entries are warnings, not errors.
func ScanContent(modsDir string) (*Content, error) {
	info, err := os.Stat(modsDir)
	if err != nil {
		return nil, fmt.Errorf("pack: mods dir %s: %w", modsDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("pack: mods dir %s: not a directory", modsDir)
	}
	entries, err := os.ReadDir(modsDir)
	if err != nil {
		return nil, fmt.Errorf("pack: mods dir %s: %w", modsDir, err)
	}
	names, err := jarNames(entries)
	if err != nil {
		return nil, err
	}

	s := &scanner{Content: &Content{
		Names:            map[string]string{},
		Tags:             map[string][]string{},
		NamespaceSources: map[string]string{},
	},
		itemNames:    map[string]string{},
		blockNames:   map[string]string{},
		seenItems:    map[string]bool{},
		seenWarnings: map[string]bool{},
		seenTags:     map[string]map[string]bool{},
		namespaces:   map[string]bool{},
	}
	for _, name := range names { // byte order, determinism rule
		s.scanJarFile(name, filepath.Join(modsDir, name), 0)
	}
	s.finish()
	return s.Content, nil
}

// jarNames lists the regular .jar files of one directory, sorted, failing
// on a case-insensitive filename collision (the portable-output hard
// error — the pair cannot coexist on macOS/Windows, so what a
// case-sensitive filesystem happens to keep must not be trusted).
func jarNames(entries []os.DirEntry) ([]string, error) {
	var names []string
	seen := make(map[string]string, len(entries)) // lower-case → first name
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue // symlinks are never followed
		}
		name := e.Name()
		if !strings.EqualFold(filepath.Ext(name), ".jar") {
			continue
		}
		lower := strings.ToLower(name)
		if first, dup := seen[lower]; dup {
			a, b := first, name
			if a > b {
				a, b = b, a
			}
			return nil, fmt.Errorf("pack: case-insensitive filename collision: %q and %q", a, b)
		}
		seen[lower] = name
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// scanner accumulates one ScanContent run, keeping the de-duplication
// state the exported collections need.
type scanner struct {
	*Content
	itemNames    map[string]string // item.* lang keys, first jar wins
	blockNames   map[string]string // block.* lang keys, first jar wins
	seenItems    map[string]bool
	seenWarnings map[string]bool
	seenTags     map[string]map[string]bool
	namespaces   map[string]bool
}

func (s *scanner) scanJarFile(name, path string, depth int) {
	f, err := os.Open(path)
	if err != nil {
		s.warnf("%s: unreadable: %v", name, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		s.warnf("%s: unreadable: %v", name, err)
		return
	}
	zr, err := zip.NewReader(f, fi.Size())
	if err != nil {
		s.warnf("%s: not a readable zip archive", name)
		return
	}
	rec := JarRecord{Name: name, Path: path}
	s.scanZip(&rec, zr, depth)
	s.Jars = append(s.Jars, rec)
	if rec.LangFiles == 0 {
		// The reference warns when a jar ships no en_us lang: item ids
		// from such a jar rest on recipe evidence alone.
		s.warnf("%s: no en_us.json lang file found", name)
	}
}

// scanZip walks one zip reader's entries in sorted path order. Nested
// jars (any META-INF/…/*.jar entry) recurse with provenance up to the
// depth bound; their JarRecord carries NestedIn and their own counts.
func (s *scanner) scanZip(rec *JarRecord, zr *zip.Reader, depth int) {
	names := make([]string, len(zr.File))
	for i, f := range zr.File {
		names[i] = f.Name
	}
	sort.Strings(names)
	for _, name := range names {
		if depth < maxNestedDepth && isNestedJarPath(name) {
			s.scanNested(rec, zr, name, depth)
			continue
		}
		switch {
		case langPathRe.MatchString(name):
			rec.LangFiles++
			s.readLang(rec, zr, name)
		case recipePathRe.MatchString(name):
			rec.RecipeFiles++
			s.readRecipe(rec, zr, name)
		case tagPathRe.MatchString(name):
			rec.TagFiles++
			s.readTag(rec, zr, name)
		}
	}
}

// isNestedJarPath reports whether an archive path is an embedded mod jar:
// any META-INF-rooted .jar entry. Fabric nests at META-INF/jars/, Forge's
// jar-in-jar and several launchers use META-INF/<group>/mod/*.jar-shaped
// paths; every such entry is scanned recursively, which is a superset of
// the META-INF/*/mod/*.jar pattern the M7 acceptance names.
func isNestedJarPath(name string) bool {
	return strings.HasPrefix(name, "META-INF/") && strings.HasSuffix(name, ".jar")
}

func (s *scanner) scanNested(outer *JarRecord, zr *zip.Reader, entry string, depth int) {
	data, ok := s.openEntry(outer.Name, zr, entry)
	if !ok {
		return
	}
	inner, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		s.warnf("%s!%s: not a readable zip archive", outer.Name, entry)
		return
	}
	rec := JarRecord{Name: outer.Name + "!" + entry, NestedIn: outer.Name}
	s.scanZip(&rec, inner, depth+1)
	s.Jars = append(s.Jars, rec)
}

// openEntry reads one zip entry fully, warning (once per distinct
// problem) on failure. BOMs are stripped: lang JSON is routinely written
// with a UTF-8 BOM and the reference decodes it as utf-8-sig.
func (s *scanner) openEntry(jar string, zr *zip.Reader, name string) ([]byte, bool) {
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			s.warnf("%s:%s: unreadable: %v", jar, name, err)
			return nil, false
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			s.warnf("%s:%s: unreadable: %v", jar, name, err)
			return nil, false
		}
		return bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), true
	}
	return nil, false // the entry vanished between listing and read: skip
}

func (s *scanner) warnf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if !s.seenWarnings[msg] {
		s.seenWarnings[msg] = true
		s.Warnings = append(s.Warnings, msg)
	}
}

// noteNamespace records a namespace with content and its first jar.
func (s *scanner) noteNamespace(ns, jar string) {
	if s.namespaces == nil {
		s.namespaces = map[string]bool{}
	}
	if !s.namespaces[ns] {
		s.namespaces[ns] = true
	}
	if _, ok := s.NamespaceSources[ns]; !ok {
		s.NamespaceSources[ns] = jar
	}
}

// readLang harvests item ids and display names from one en_us.json, on
// the reference's rules (extract_item_ids.py): an `item.<ns>.<path>` or
// `block.<ns>.<path>` key whose path is a bare [a-z0-9_]+ token names the
// item `<ns>:<path>`; anything else is a tooltip, subtitle or description
// key. Display names keep the string value when it is one.
func (s *scanner) readLang(rec *JarRecord, zr *zip.Reader, name string) {
	data, ok := s.openEntry(rec.Name, zr, name)
	if !ok {
		return
	}
	var entries map[string]any
	if err := json.Unmarshal(data, &entries); err != nil {
		s.warnf("%s:%s: unreadable (%v)", rec.Name, name, err)
		return
	}
	ns := langPathRe.FindStringSubmatch(name)[1]
	s.noteNamespace(ns, rec.Name)
	for key, value := range entries {
		m := entryKeyRe.FindStringSubmatch(key)
		if m == nil {
			continue
		}
		idNS, path := m[1], m[2]
		if !validPathRe.MatchString(path) {
			continue // tooltip / subtitle / description key
		}
		id := idNS + ":" + path
		s.addItem(id)
		if str, isStr := value.(string); isStr {
			// item.* beats block.* for the same id; first jar in scan
			// order wins within one kind (scan order is byte order).
			if _, seen := s.itemNames[id]; !seen {
				if strings.HasPrefix(key, "item.") {
					s.itemNames[id] = str
				} else if _, seenB := s.blockNames[id]; !seenB {
					s.blockNames[id] = str
				}
			}
		}
	}
}

// addItem records an item id, keeping the Items slice de-duplicated.
func (s *scanner) addItem(id string) {
	if s.seenItems == nil {
		s.seenItems = map[string]bool{}
	}
	if !s.seenItems[id] {
		s.seenItems[id] = true
		s.Items = append(s.Items, id)
	}
}

// readRecipe reads one datapack recipe: type, result (item + count),
// ingredients (item ids and tags), and the mods its condition blocks
// require. Only the ids FUQ's manifest semantics trust (values of
// `item:`/`id:` keys) join Content.Items; the full ingredient walk —
// which also reads bare-string shorthand ingredients and `tag:` keys —
// feeds the recipe's Ingredients for the generator's graph.
func (s *scanner) readRecipe(rec *JarRecord, zr *zip.Reader, name string) {
	data, ok := s.openEntry(rec.Name, zr, name)
	if !ok {
		return
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		s.warnf("%s:%s: unreadable (%v)", rec.Name, name, err)
		return
	}
	recipe, isObj := doc.(map[string]any)
	if !isObj {
		return // a recipe list file or similar: nothing to read
	}
	s.noteNamespace(recipePathRe.FindStringSubmatch(name)[1], rec.Name)

	r := Recipe{Jar: rec.Name, File: name, Namespace: recipePathRe.FindStringSubmatch(name)[1]}
	if t, isStr := recipe["type"].(string); isStr {
		r.Type = t
	}
	r.Result, r.ResultCount = resultOf(recipe)
	// Manifest-grade ids: every `item:`/`id:` string value anywhere in
	// the recipe (the reference's _item_ids_in — ingredients included,
	// because a recipe naming an id is proof the id exists).
	for _, id := range manifestIDs(recipe) {
		s.addItem(id)
	}
	// Graph-grade ingredients: item ids and tags, for dependency edges.
	seen := map[string]bool{}
	for _, tok := range ingredientTokens(recipe) {
		if !seen[tok] {
			seen[tok] = true
			r.Ingredients = append(r.Ingredients, tok)
		}
	}
	sort.Strings(r.Ingredients)
	r.GatedBy = requiredMods(recipe)
	sort.Strings(r.GatedBy)
	s.Recipes = append(s.Recipes, r)
}

// resultOf extracts a recipe's result item and count, mirroring FUQ
// derive_chapter's _result_of (result/output/offspring keys, string or
// {id/item: "..."} object) and accepting `results` lists (first entry
// wins, deterministic). The `count` field of the result object carries
// the item count when present.
func resultOf(recipe map[string]any) (string, int64) {
	for _, key := range []string{"result", "output", "results", "offspring"} {
		v, ok := recipe[key]
		if !ok {
			continue
		}
		if list, isList := v.([]any); isList {
			if len(list) == 0 {
				continue
			}
			v = list[0]
		}
		if str, isStr := v.(string); isStr {
			return itemID(str), 0
		}
		if obj, isObj := v.(map[string]any); isObj {
			for _, inner := range []string{"id", "item"} {
				if str, isStr := obj[inner].(string); isStr && strings.Contains(str, ":") {
					count := int64(0)
					if n, isNum := obj["count"].(float64); isNum {
						count = int64(n)
					}
					return itemID(str), count
				}
			}
		}
	}
	return "", 0
}

// itemID normalises a raw id string: leading `#` stripped (a tag ref
// slipped into a result slot is not an item).
func itemID(str string) string {
	return strings.TrimPrefix(str, "#")
}

// ingredientSkipKeys are the keys whose values never name recipe
// ingredients. Ported from the two reference walkers:
// derive_chapter's condition/result exclusions plus extract_item_ids'
// _NON_ITEM_KEYS — entity types, bookkeeping, condition and result
// fields. `type` is excluded at every level so a nested
// {"type": "minecraft:item"} ingredient wrapper does not become a junk
// "minecraft:item" node (the reference survives that accident only
// because its resolver silently drops foreign junk; being explicit is
// the intent, and the generator still WARNs and drops unknown tokens).
var ingredientSkipKeys = map[string]bool{
	"type":     true,
	"category": true, "group": true, "recipe_book_group": true,
	"advancement": true,
	// condition blocks
	"neoforge:conditions": true, "forge:conditions": true,
	"conditions": true, "fabric:conditions": true,
	// result fields (the ingredient walk must not walk the output side)
	"result": true, "output": true, "results": true, "offspring": true,
	// entities, fluids, world, bookkeeping
	"entity": true, "entity_type": true, "mob": true, "bee": true,
	"parent1": true, "parent2": true, "parent": true,
	"modid": true, "fluid": true, "dimension": true, "biome": true,
	"structure": true, "block": true,
	// component data (entity NBT inside spawn eggs etc.)
	"components": true, "minecraft:entity_data": true, "entity_data": true,
}

// ingredientTokens walks a recipe and returns every ingredient token:
// item ids for `item`/`id` string values and bare strings containing
// ":", tags as "#ns:path" for `tag` keys and "#" strings. It is
// derive_chapter's _ids_in with the tag distinction kept (the generator
// needs tags as tags to resolve alternatives), the skip list applied, and
// it never walks the result side (the caller's chosen-recipe logic adds
// the result as the node, not as an input).
func ingredientTokens(node any) []string {
	var found []string
	var walk func(n any)
	walk = func(n any) {
		switch v := n.(type) {
		case string:
			if strings.Contains(v, ":") {
				if strings.HasPrefix(v, "#") {
					found = append(found, v) // "#ns:path" — keep the marker
				} else {
					found = append(found, v)
				}
			}
		case map[string]any:
			for key, value := range v {
				if ingredientSkipKeys[key] {
					continue
				}
				switch key {
				case "tag":
					if str, isStr := value.(string); isStr && strings.Contains(str, ":") {
						found = append(found, "#"+strings.TrimPrefix(str, "#"))
						continue
					}
				case "item", "id":
					// fall through to the generic walk below
				}
				walk(value)
			}
		case []any:
			for _, value := range v {
				walk(value)
			}
		}
	}
	walk(node)
	return found
}

// manifestSkipKeys are the keys whose values never name an item for the
// MANIFEST walk — extract_item_ids.py's _NON_ITEM_KEYS. Unlike the
// ingredient walk, result fields are NOT skipped here: a recipe's result
// id is the strongest evidence an item exists.
var manifestSkipKeys = map[string]bool{
	"type":     true,
	"category": true, "group": true, "recipe_book_group": true,
	"advancement": true,
	// condition blocks
	"neoforge:conditions": true, "forge:conditions": true,
	"conditions": true, "fabric:conditions": true,
	// entities, fluids, world, bookkeeping
	"entity": true, "entity_type": true, "mob": true, "bee": true,
	"parent1": true, "parent2": true, "parent": true,
	"modid": true, "fluid": true, "dimension": true, "biome": true,
	"structure": true, "block": true,
	// component data (entity NBT inside spawn eggs etc.)
	"components": true, "minecraft:entity_data": true, "entity_data": true,
}

// manifestIDs walks a recipe and returns every id that is unambiguously
// an item: the value of an `item:` or `id:` key that is a namespaced
// string and not a tag reference. It is extract_item_ids.py's
// _item_ids_in (the manifest reference): a bare namespaced string can be
// anything — Productive Bees' bee_conversion carries entity types in
// plain `source`/`result` fields — so only item/id key values count,
// with the non-item keys skipped.
func manifestIDs(node any) []string {
	var found []string
	var walk func(n any)
	walk = func(n any) {
		switch v := n.(type) {
		case map[string]any:
			for key, value := range v {
				if manifestSkipKeys[key] {
					continue
				}
				if key == "item" || key == "id" {
					if str, isStr := value.(string); isStr &&
						strings.Contains(str, ":") && !strings.HasPrefix(str, "#") {
						found = append(found, str)
						continue
					}
				}
				walk(value)
			}
		case []any:
			for _, value := range v {
				walk(value)
			}
		}
	}
	walk(node)
	return found
}

// conditionKeys are the recipe fields that describe when a recipe
// applies; the ids inside them are not ingredients.
var conditionKeys = []string{"neoforge:conditions", "forge:conditions", "conditions", "fabric:conditions"}

// requiredMods ports FUQ derive_chapter's required_mods rule: the mods a
// recipe's condition blocks insist on, ignoring negated ones. A
// `{"type": "neoforge:mod_loaded", "modid": "x"}` condition means the
// recipe only exists when x is installed; wrapped in `:not` it means the
// opposite and must not count.
func requiredMods(recipe map[string]any) []string {
	var needed []string
	seen := map[string]bool{}
	var walk func(node any, negated bool)
	walk = func(node any, negated bool) {
		switch v := node.(type) {
		case map[string]any:
			kind, _ := v["type"].(string)
			if strings.HasSuffix(kind, ":not") {
				walk(v["value"], !negated)
				return
			}
			if strings.HasSuffix(kind, ":mod_loaded") && !negated {
				if modid, isStr := v["modid"].(string); isStr && !seen[modid] {
					seen[modid] = true
					needed = append(needed, modid)
				}
			}
			for key, value := range v {
				if key != "type" {
					walk(value, negated)
				}
			}
		case []any:
			for _, value := range v {
				walk(value, negated)
			}
		}
	}
	for _, key := range conditionKeys {
		if cond, ok := recipe[key]; ok {
			walk(cond, false)
		}
	}
	return needed
}

// readTag reads one tag definition file: `values` entries, a bare string
// or {"id": "…" object, optionally "#"-prefixed when the entry references
// another tag. Members are stored without the "#": the generator decides
// tag-ness by membership in the tag map (derive_chapter's resolve rule).
func (s *scanner) readTag(rec *JarRecord, zr *zip.Reader, name string) {
	data, ok := s.openEntry(rec.Name, zr, name)
	if !ok {
		return
	}
	var doc struct {
		Values []any `json:"values"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		s.warnf("%s:%s: unreadable (%v)", rec.Name, name, err)
		return
	}
	m := tagPathRe.FindStringSubmatch(name)
	tagID := m[1] + ":" + m[2]
	s.noteNamespace(m[1], rec.Name)
	if s.seenTags == nil {
		s.seenTags = map[string]map[string]bool{}
	}
	if s.seenTags[tagID] == nil {
		s.seenTags[tagID] = map[string]bool{}
	}
	for _, entry := range doc.Values {
		var value string
		switch v := entry.(type) {
		case string:
			value = v
		case map[string]any:
			if str, isStr := v["id"].(string); isStr {
				value = str
			}
		}
		if value == "" {
			continue
		}
		value = strings.TrimPrefix(value, "#")
		if !s.seenTags[tagID][value] {
			s.seenTags[tagID][value] = true
			s.Tags[tagID] = append(s.Tags[tagID], value)
		}
	}
	sort.Strings(s.Tags[tagID])
}

// finish sorts and finalises every collection (scan order of jars is
// already byte order, so Jars needs no sort; Recipes are ordered by
// (Result, Type, File, Jar) below; Items and Warnings by their bytes).
func (s *scanner) finish() {
	sort.Strings(s.Items)
	// Recipes in registry-name byte order: the result item id leads, then
	// the recipe type, then the file and provenance jar.
	sort.Slice(s.Recipes, func(i, j int) bool {
		a, b := s.Recipes[i], s.Recipes[j]
		if a.Result != b.Result {
			return a.Result < b.Result
		}
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Jar < b.Jar
	})
	// Names: item.* keys win over block.* keys for the same id.
	for id, name := range s.blockNames {
		if _, has := s.itemNames[id]; !has {
			s.Names[id] = name
		}
	}
	for id, name := range s.itemNames {
		s.Names[id] = name
	}
	// Jars: a nested jar's record is appended while its outer is still
	// being walked, so the slice is sorted by provenance name here.
	sort.Slice(s.Jars, func(i, j int) bool { return s.Jars[i].Name < s.Jars[j].Name })
	s.Namespaces = nil
	for ns := range s.namespaces {
		s.Namespaces = append(s.Namespaces, ns)
	}
	sort.Strings(s.Namespaces)
	sort.Strings(s.Warnings)
}
