package merge

// Lang merging (§6.3): donor lang keys merge into the target's lang file(s)
// following the BOOK's style.
//
//   - lang-style target: the donor keys that belong to merged content are
//     re-keyed through the id remap and added to the target's lang file of
//     the same locale (created when the target lacks it); EXISTING KEYS
//     ALWAYS WIN — the target book's authored text is never clobbered.
//     Group-title keys are kept only for groups the merge added or reused.
//   - inline-style target: display text lives in the chapter documents,
//     which travel with their inline text; the donor's lang keys would be
//     an upconversion the plan forbids (§2: "No upconverter step in either
//     direction"), so they are dropped and counted, never half-applied.
//
// A touched lang file converges to the canonical writer's alphabetical-key
// output with its own dominant line ending (§6.2/§6.4); a new lang file
// takes the book's majority ending.

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/snbt"
)

// langDelta reports the key counts.
type langDelta struct {
	Added   int
	Dropped int
}

// mergedIDs is the set of ids the merge brings in: the remap's values (every
// id of the selection after its id path).
func mergedIDs(remap map[string]string) map[string]bool {
	out := map[string]bool{}
	for _, new := range remap {
		out[new] = true
	}
	return out
}

// langFileTouched reports whether merging lf would change the target's lang
// file for that locale (pure — used for the backup list before anything is
// written).
func langFileTouched(lf book.LangFile, remap map[string]string, keepID map[string]bool, plan *groupPlan, target *book.Book) bool {
	joinedGroups := map[string]bool{}
	for _, gid := range plan.AddIDs {
		joinedGroups[gid] = true
	}
	for _, r := range plan.Reused {
		joinedGroups[r[1]] = true
	}
	var targetDoc *snbt.Compound
	for _, tl := range target.Lang {
		if tl.Locale == lf.Locale {
			targetDoc = tl.Doc()
			break
		}
	}
	if targetDoc == nil {
		return true // a new lang file
	}
	for _, e := range lf.Entries() {
		key, keep := filterKey(e.Key, remap, keepID, joinedGroups)
		if !keep {
			continue
		}
		if _, exists := targetDoc.Get(key); !exists {
			return true // a key the target lacks
		}
	}
	return false
}

// mergeLang merges the donor lang keys into the merged book's lang files.
// remap is the id path's old->new map (its values are the merged ids).
func mergeLang(ts []*transformedChapter, plan *groupPlan, remap map[string]string, donor *book.Book, target *book.Book, outDir string, warn func(string)) (langDelta, error) {
	delta := langDelta{}
	if len(donor.Lang) == 0 {
		return delta, nil
	}

	// The merged ids: the remap's values (every id of the selection after
	// its id path). A donor key whose id is not in the remap belongs to
	// unmerged content and is dropped — the oracle's raw-donor path filters
	// exactly like this; its prepared-donor path merged everything and let
	// R10 complain.
	keepID := map[string]bool{}
	for _, new := range remap {
		keepID[new] = true
	}
	// Group-title keys are kept only for groups the merge adds or joins.
	joinedGroups := map[string]bool{}
	for _, gid := range plan.AddIDs {
		joinedGroups[gid] = true
	}
	for _, r := range plan.Reused {
		joinedGroups[r[1]] = true
	}

	if target.Style() != book.StyleLang {
		count := 0
		for _, lf := range donor.Lang {
			for _, e := range lf.Entries() {
				if isBookLangKey(e.Key) {
					count++
				}
			}
		}
		if count > 0 {
			warn(fmt.Sprintf("target is inline-style: %d donor lang key(s) dropped (no upconverter — PLAN §2)", count))
		}
		delta.Dropped = count
		return delta, nil
	}

	// Per donor locale file: merge into the target's same-locale file.
	dropped := 0
	for _, lf := range donor.Lang {
		var keys []kv
		for _, e := range lf.Entries() {
			key, keep := filterKey(e.Key, remap, keepID, joinedGroups)
			if !keep {
				if isBookLangKey(e.Key) {
					dropped++
				}
				continue
			}
			keys = append(keys, kv{key: key, value: e.Value})
		}
		if len(keys) == 0 {
			continue
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i].key < keys[j].key })

		// The target's file for this locale (or a new one).
		name := lf.Locale + ".snbt"
		path := filepath.Join(outDir, "lang", name)
		var doc *snbt.Compound
		exists := false
		for _, tl := range target.Lang {
			if tl.Locale == lf.Locale {
				doc = tl.Doc()
				exists = true
				break
			}
		}
		if !exists {
			doc = &snbt.Compound{}
		}

		// Existing keys always win: add only the keys the target lacks.
		added := 0
		for _, e := range keys {
			if _, ok := doc.Get(e.key); ok {
				continue
			}
			setField(doc, e.key, e.value)
			added++
		}
		if added == 0 {
			continue // the lang file is untouched — no rewrite
		}
		nl := fileNewline(path)
		if !exists {
			nl = bookNewline(outDir)
		}
		if err := writeCanonical(path, doc, nl); err != nil {
			return delta, err
		}
		delta.Added += added
	}
	delta.Dropped = dropped
	return delta, nil
}

// filterKey decides one donor lang key's fate. Keys are
// chapter.<id>.*, quest.<id>.* (kept when the id survives the merge) and
// chapter_group.<id>.title (kept when the merge adds or joins the group).
// The closed key set (§1.3) means anything else is not a book lang key.
func filterKey(key string, remap map[string]string, keepID map[string]bool, joinedGroups map[string]bool) (string, bool) {
	for _, prefix := range []string{"chapter_group.", "chapter.", "quest."} {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		rest := key[len(prefix):]
		dot := strings.Index(rest, ".")
		if dot < 0 {
			return "", false
		}
		old, suffix := rest[:dot], rest[dot+1:]
		newID, remapped := remap[old]
		if !remapped {
			return "", false // unmerged content
		}
		if prefix == "chapter_group." {
			if !joinedGroups[newID] {
				return "", false
			}
		} else if !keepID[newID] {
			return "", false
		}
		return prefix + newID + "." + suffix, true
	}
	return "", false
}

type kv struct {
	key   string
	value snbt.Value
}

func isBookLangKey(key string) bool {
	return strings.HasPrefix(key, "chapter_group.") ||
		strings.HasPrefix(key, "chapter.") ||
		strings.HasPrefix(key, "quest.")
}
