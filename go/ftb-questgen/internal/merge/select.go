package merge

// Donor chapter selection, mirroring merge_book.py::donor_chapters and its
// select_chapter: explicit --chapter (file stem, filename field, or exact
// title — most quests wins a title tie), --title regex (case-insensitive,
// most quests wins when a mod name also appears elsewhere), --only for a
// prepared donor. The default (no flags) is every donor chapter — the
// oracle's `--all` prepared-donor default; the oracle's biggest-chapter
// heuristic belongs to its raw-donor single-chapter flow, which our
// --chapter/--title flags cover explicitly.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/snbt"
)

// donorChapter is one selected donor chapter before its id path runs.
type donorChapter struct {
	Stem     string // file stem, e.g. "mod_chapter"
	Filename string // the filename FIELD ("" when absent)
	Doc      *snbt.Compound
}

// title returns the chapter's display title: the lang key for lang-style
// donors, the inline `title` field otherwise.
func (d *donorChapter) title(donor *book.Book) string {
	if id := scalarText(d.Doc, "id"); id != "" {
		for _, lf := range donor.Lang {
			key := "chapter." + id + ".title"
			if v, ok := lf.Doc().Get(key); ok {
				if s, ok := v.(*snbt.Scalar); ok && s.Kind == snbt.KindString {
					return s.Text()
				}
			}
		}
	}
	if t := scalarText(d.Doc, "title"); t != "" {
		return t
	}
	return d.Filename
}

func (d *donorChapter) questCount() int {
	v, ok := d.Doc.Get("quests")
	if !ok {
		return 0
	}
	list, ok := v.(*snbt.List)
	if !ok {
		return 0
	}
	n := 0
	for i := range list.Items {
		if _, ok := list.Items[i].Value.(*snbt.Compound); ok {
			n++
		}
	}
	return n
}

func (d *donorChapter) matches(name string) bool {
	return d.Stem == name || (d.Filename != "" && d.Filename == name)
}

func scalarText(doc *snbt.Compound, key string) string {
	v, ok := doc.Get(key)
	if !ok {
		return ""
	}
	s, ok := v.(*snbt.Scalar)
	if !ok || s.Kind != snbt.KindString {
		return ""
	}
	return s.Text()
}

// selectChapters resolves which donor chapters merge. Order is deterministic
// (byte order of the file stems, book.Load's chapter order).
func selectChapters(donor *book.Book, opts Options) ([]*donorChapter, error) {
	var all []*donorChapter
	for _, c := range donor.Chapters {
		d := &donorChapter{
			Stem:     strings.TrimSuffix(c.Filename, ".snbt"),
			Filename: scalarText(c.Doc(), "filename"),
			Doc:      c.Doc(),
		}
		all = append(all, d)
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("merge: no donor chapters under %s", donor.Dir+"/chapters")
	}

	// --only: a prepared donor's chapter list (stems or filename fields).
	if len(opts.Only) > 0 {
		if opts.Chapter != "" || opts.Title != "" {
			return nil, fmt.Errorf("merge: --only selects a prepared donor; --chapter/--title select a raw donor — pass one, not both")
		}
		wanted := map[string]bool{}
		for _, n := range opts.Only {
			wanted[n] = true
		}
		var picked []*donorChapter
		seen := map[string]bool{}
		for _, d := range all {
			if d.matches(keyOf(wanted, d)) {
				picked = append(picked, d)
				seen[d.Stem] = true
				if d.Filename != "" {
					seen[d.Filename] = true
				}
			}
		}
		var missing []string
		for _, n := range opts.Only {
			if !seen[n] {
				missing = append(missing, n)
			}
		}
		if len(missing) > 0 {
			// The oracle warns and continues; the merge is still useful.
			fmt.Printf("WARN donor has no chapter(s): %s\n", strings.Join(missing, " "))
		}
		if len(picked) == 0 {
			return nil, fmt.Errorf("merge: nothing to merge (no --only chapter matched)")
		}
		return picked, nil
	}

	if opts.Chapter != "" && opts.Title != "" {
		return nil, fmt.Errorf("merge: --chapter and --title are alternatives — pass one")
	}

	if opts.Chapter != "" {
		for _, d := range all {
			if d.matches(opts.Chapter) {
				return []*donorChapter{d}, nil
			}
		}
		// Users think in mod names: accept an exact title too.
		var titled []*donorChapter
		want := strings.ToLower(strings.TrimSpace(opts.Chapter))
		for _, d := range all {
			if strings.ToLower(strings.TrimSpace(d.title(donor))) == want {
				titled = append(titled, d)
			}
		}
		if len(titled) == 1 {
			return []*donorChapter{titled[0]}, nil
		}
		if len(titled) > 1 {
			best := maxByQuests(titled)
			fmt.Printf("WARN %q matches %d chapter titles; picked %s (%d quests)\n",
				opts.Chapter, len(titled), best.Stem, best.questCount())
			return []*donorChapter{best}, nil
		}
		known := knownTitles(all, donor)
		return nil, fmt.Errorf("merge: no donor chapter named %q (available: %s)", opts.Chapter, known)
	}

	if opts.Title != "" {
		rx, err := regexp.Compile("(?i)" + opts.Title)
		if err != nil {
			return nil, fmt.Errorf("merge: --title: %v", err)
		}
		var matches []*donorChapter
		for _, d := range all {
			if rx.MatchString(d.title(donor)) {
				matches = append(matches, d)
			}
		}
		if len(matches) == 0 {
			known := knownTitles(all, donor)
			return nil, fmt.Errorf("merge: no donor chapter title matches %q (available: %s)", opts.Title, known)
		}
		best := maxByQuests(matches)
		if len(matches) > 1 {
			fmt.Printf("WARN %q matched %d chapters; picked %s (%s, %d quests)\n",
				opts.Title, len(matches), best.Stem, best.title(donor), best.questCount())
		}
		return []*donorChapter{best}, nil
	}

	// Default: every donor chapter (the oracle's prepared-donor default,
	// --all). A single chapter is picked explicitly with --chapter/--title.
	return all, nil
}

// keyOf resolves one --only entry to the chapter it names. Names match stems
// or filename fields; the map carries the raw names so unmatched ones still
// warn.
func keyOf(wanted map[string]bool, d *donorChapter) string {
	if wanted[d.Stem] {
		return d.Stem
	}
	return d.Filename
}

func maxByQuests(ds []*donorChapter) *donorChapter {
	best := ds[0]
	for _, d := range ds[1:] {
		if d.questCount() > best.questCount() {
			best = d
		}
	}
	return best
}

func knownTitles(all []*donorChapter, donor *book.Book) string {
	parts := make([]string, 0, len(all))
	for _, d := range all {
		t := d.title(donor)
		if t == "" {
			t = "untitled"
		}
		parts = append(parts, d.Stem+"="+t)
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}
