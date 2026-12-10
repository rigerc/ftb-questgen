package merge

// Selection semantics (merge_book.py's select_chapter/donor_chapters, the
// oracle): --chapter by stem / filename field / exact title, --title regex
// (most quests wins), --only for a prepared donor, and the default
// heuristic with its WARN.

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSelectByChapterName(t *testing.T) {
	donor := mustDonor(t, fixture("donor-reuse"))
	ch, err := selectChapters(donor, Options{Chapter: "kit_user"})
	if err != nil || len(ch) != 1 || ch[0].Stem != "kit_user" {
		t.Errorf("select by stem = %v, %v", ch, err)
	}
}

func TestSelectByTitleRegex(t *testing.T) {
	donor := mustDonor(t, fixture("donor-foreign"))
	ch, err := selectChapters(donor, Options{Title: `cool`})
	if err != nil || len(ch) != 1 || ch[0].Stem != "cool_mod" {
		t.Errorf("select by title = %v, %v", ch, err)
	}

	// No match names the available chapters.
	_, err = selectChapters(donor, Options{Title: `nomatch-xyz`})
	if err == nil || !strings.Contains(err.Error(), "no donor chapter title matches") || !strings.Contains(err.Error(), "cool_mod=Cool Mod") {
		t.Errorf("no-match error = %v", err)
	}
}

func TestSelectByExactTitle(t *testing.T) {
	donor := mustDonor(t, fixture("donor-group-reuse"))
	ch, err := selectChapters(donor, Options{Chapter: "Joining In"})
	if err != nil || len(ch) != 1 || ch[0].Stem != "joiner" {
		t.Errorf("select by exact title = %v, %v", ch, err)
	}
}

func TestSelectByOnly(t *testing.T) {
	donor := mustDonor(t, fixture("donor-foreign"))
	ch, err := selectChapters(donor, Options{Only: []string{"cool_mod", "not-there"}})
	if err != nil || len(ch) != 1 || ch[0].Stem != "cool_mod" {
		t.Errorf("select by --only = %v, %v", ch, err)
	}

	// --only is a prepared-donor flag; --chapter/--title are the raw path.
	_, err = selectChapters(donor, Options{Only: []string{"cool_mod"}, Chapter: "x"})
	if err == nil || !strings.Contains(err.Error(), "pass one, not both") {
		t.Errorf("mixed flags error = %v", err)
	}

	// An --only name that is another chapter's stem must not leak in
	// through the filename field (the trivial self-match bug).
	golden := mustDonor(t, filepath.Join("..", "..", "testdata", "golden", "build", "lang"))
	ch, err = selectChapters(golden, Options{Only: []string{"examplemod_basics"}})
	if err != nil || len(ch) != 1 || ch[0].Stem != "examplemod_basics" {
		t.Errorf("--only examplemod_basics = %v, %v (machines must not leak in)", ch, err)
	}
}

func TestSelectRefusesUnknownChapter(t *testing.T) {
	donor := mustDonor(t, fixture("donor-reuse"))
	_, err := selectChapters(donor, Options{Chapter: "no_such_chapter"})
	if err == nil || !strings.Contains(err.Error(), "no donor chapter named") {
		t.Errorf("error = %v", err)
	}
}
