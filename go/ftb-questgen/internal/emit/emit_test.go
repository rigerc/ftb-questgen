package emit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/gates"
	"ftb-questgen/internal/layout"
	"ftb-questgen/internal/qid"
	"ftb-questgen/internal/snbt"
	"ftb-questgen/internal/spec"
	"ftb-questgen/internal/style"
)

// pinnedSpec loads the committed 20-quest fixture (the golden spec).
func pinnedSpec(t *testing.T) *spec.Spec {
	t.Helper()
	data, err := os.ReadFile("../../testdata/specs/twenty_quests.json")
	if err != nil {
		t.Fatalf("read pinned spec: %v", err)
	}
	sp, err := spec.Decode(data)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if errs := spec.Validate(sp); len(errs) > 0 {
		t.Fatalf("Validate: %v", errs)
	}
	return sp
}

func buildSpec(t *testing.T, dir string, opts Options) Result {
	t.Helper()
	sp := pinnedSpec(t)
	res, err := Build(sp, opts)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return res
}

// TestBuildLangStyleBook: the full acceptance path for the lang fixture —
// files written, loads through internal/book, style detected structurally,
// lint and layout clean of hard findings.
func TestBuildLangStyleBook(t *testing.T) {
	dir := t.TempDir()
	res := buildSpec(t, dir, Options{Style: style.StyleLang, Locale: "en_us", Dir: dir})

	if res.Chapters != 2 || res.Quests != 20 || res.Tables != 3 {
		t.Fatalf("result = %d chapters, %d quests, %d tables", res.Chapters, res.Quests, res.Tables)
	}
	wantFiles := []string{
		"chapter_groups.snbt",
		"chapters/examplemod_basics.snbt",
		"chapters/examplemod_machines.snbt",
		"lang/en_us.snbt",
		"reward_tables/mob_drops.snbt",
		"reward_tables/starter_kit.snbt",
		"reward_tables/tools.snbt",
	}
	if strings.Join(res.Files, "\n") != strings.Join(wantFiles, "\n") {
		t.Fatalf("files = %v", res.Files)
	}

	b, err := book.Load(dir)
	if err != nil {
		t.Fatalf("book.Load: %v", err)
	}
	if got := b.Style(); got != book.StyleLang {
		t.Errorf("book style = %s, want lang", got)
	}
	assertClean(t, b, res.Findings)
}

// TestBuildInlineStyleBook: the same spec built as inline — both style
// fixtures load, each with the expected style detected structurally.
func TestBuildInlineStyleBook(t *testing.T) {
	dir := t.TempDir()
	res := buildSpec(t, dir, Options{Style: style.StyleInline, Dir: dir})

	for _, f := range res.Files {
		if strings.HasPrefix(f, "lang/") {
			t.Errorf("inline-style book must not carry a lang file: %s", f)
		}
	}
	if res.Tables != 3 {
		t.Errorf("tables = %d", res.Tables)
	}

	b, err := book.Load(dir)
	if err != nil {
		t.Fatalf("book.Load: %v", err)
	}
	if got := b.Style(); got != book.StyleInline {
		t.Errorf("book style = %s, want inline", got)
	}

	// Inline text must be in the chapter; the lang file must not exist.
	c := b.Chapters[0]
	if got := c.Title(); got != "Example Mod: Basics" {
		t.Errorf("chapter title = %q", got)
	}
	q := c.Quests()[0]
	if got := q.Title(); got != "Raw Ore" {
		t.Errorf("templated quest title = %q", got)
	}
	assertClean(t, b, res.Findings)
}

// TestTODOProseTokensFlaggedAsR9Warn pins the acceptance: the draft tokens
// reach the book as-is and are flagged WARN by R9 — never hard.
func TestTODOProseTokensFlaggedAsR9Warn(t *testing.T) {
	dir := t.TempDir()
	res := buildSpec(t, dir, Options{Style: style.StyleLang, Dir: dir})

	b, err := book.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	var todoWarns int
	for _, f := range gates.LintBook(b) {
		if f.Rule == gates.R9 {
			if f.Severity != gates.Warn {
				t.Fatalf("TODO token flagged hard: %s", f)
			}
			todoWarns++
		}
	}
	if todoWarns == 0 {
		t.Fatalf("no R9 findings — the draft tokens were not flagged")
	}
	if todoWarns != 20 {
		t.Errorf("TODO warns = %d, want one per drafted quest (20)", todoWarns)
	}
	// and the tokens survive verbatim — in lang for a lang-style book (the
	// inline build's chapter carries them; see TestTODOProseInline).
	data, err := os.ReadFile(filepath.Join(dir, "lang", "en_us.snbt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "TODO:examplemod.ore_sample.desc") {
		t.Errorf("TODO token did not pass through verbatim")
	}
	_ = res
}

// TestTODOProseInline: the inline build keeps the draft tokens in-chapter.
func TestTODOProseInline(t *testing.T) {
	dir := t.TempDir()
	buildSpec(t, dir, Options{Style: style.StyleInline, Dir: dir})
	data, err := os.ReadFile(filepath.Join(dir, "chapters", "examplemod_basics.snbt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "TODO:examplemod.ore_sample.desc") {
		t.Errorf("TODO token did not pass through verbatim in the inline chapter")
	}
}

// TestComputedQIDs pins the id scheme on the built book: chapter ids on
// their slot, quest/task/reward indexes, module-wide CC=00 tables.
func TestComputedQIDs(t *testing.T) {
	dir := t.TempDir()
	buildSpec(t, dir, Options{Style: style.StyleLang, Dir: dir})

	b, err := book.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Chapter 1 (slot 1), module 0x70: id 7B70010200000001, group CC=00.
	if got := b.Chapters[0].ID(); got != "7B70010200000001" {
		t.Errorf("chapter 1 id = %s", got)
	}
	if got := b.Chapters[0].Group(); got != "7B70000100000001" {
		t.Errorf("chapter 1 group = %s", got)
	}
	if got := b.Chapters[1].ID(); got != "7B70020200000001" {
		t.Errorf("chapter 2 id = %s", got)
	}
	// Quest 1 of chapter 1 → owner 1, index 0; first reward index 11.
	quests := b.Chapters[0].Quests()
	if got := quests[0].ID(); got != "7B70010300010000" {
		t.Errorf("quest 1 id = %s", got)
	}
	rewardID := nodeID(t, quests[0], "rewards", 0)
	if got := rewardID; got != "7B7001050001000B" {
		t.Errorf("reward 1 id = %s (rewards start at index 11)", got)
	}
	taskID := nodeID(t, quests[0], "tasks", 0)
	if got := taskID; got != "7B70010400010001" {
		t.Errorf("task 1 id = %s", got)
	}
	// The two-task quest (ore_doubler, chapter 2 owner 2) gets indexes 1, 2.
	c2 := b.Chapters[1]
	od := c2.Quests()[1]
	if got := od.ID(); got != "7B70020300020000" {
		t.Errorf("ore_doubler id = %s", got)
	}
	if got := nodeID(t, od, "tasks", 1); got != "7B70020400020002" {
		t.Errorf("task 2 id = %s", got)
	}
	if got := nodeID(t, od, "rewards", 1); got != "7B7002050002000C" {
		t.Errorf("reward 2 id = %s (index 12)", got)
	}
	// Tables are CC=00 module-wide, in namespace order.
	wantTables := []string{"7B70000600000001", "7B70000600000002", "7B70000600000003"}
	for i, want := range wantTables {
		if got := b.Tables[i].ID(); got != want {
			t.Errorf("table %d id = %s, want %s", i, got, want)
		}
	}
	// The quest's table_id long is the table id's signed-long form.
	long, err := qid.ToLong("7B70000600000001")
	if err != nil {
		t.Fatal(err)
	}
	choice := findChoiceReward(t, b)
	if got := choice; got != long {
		t.Errorf("table_id = %d, want %d (the table id's signed-long form)", got, long)
	}
	// Table entries sit on the table_entry scheme with owner = table no.
	data, err := os.ReadFile(filepath.Join(dir, "reward_tables", "mob_drops.snbt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"7B70000700010001"`) {
		t.Errorf("table entry id missing: %s", data)
	}
}

// TestBuildDeterministic pins the golden property: same spec → byte-identical
// output across reruns (ids are computed, no seed needed).
func TestBuildDeterministic(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	buildSpec(t, dirA, Options{Style: style.StyleLang, Dir: dirA})
	buildSpec(t, dirB, Options{Style: style.StyleLang, Dir: dirB})
	assertSameTree(t, dirA, dirB)
}

func TestBuildDeterministicInline(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	buildSpec(t, dirA, Options{Style: style.StyleInline, Dir: dirA})
	buildSpec(t, dirB, Options{Style: style.StyleInline, Dir: dirB})
	assertSameTree(t, dirA, dirB)
}

// TestRefusesNonEmptyOut pins the two-regime policy: nothing here rewrites
// existing files.
func TestRefusesNonEmptyOut(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sp := pinnedSpec(t)
	if _, err := Build(sp, Options{Style: style.StyleLang, Dir: dir}); err == nil {
		t.Fatal("build into a non-empty dir must be refused")
	}
}

// TestModuleOutsideReservedBlock: generated ids must never risk a FUQ
// library module.
func TestModuleOutsideReservedBlock(t *testing.T) {
	sp := pinnedSpec(t)
	if _, err := Build(sp, Options{Style: style.StyleLang, Dir: t.TempDir(), Module: 0x01}); err == nil {
		t.Fatal("module 0x01 must be refused")
	}
}

// TestMinimalSpecBuilds: the smallest spec produces a loadable book.
func TestMinimalSpecBuilds(t *testing.T) {
	dir := t.TempDir()
	sp, err := spec.Decode([]byte(`{
		"chapters": [{"filename": "only", "quests": [{
			"id": "start", "tasks": [{"type": "checkmark"}],
			"rewards": [{"type": "xp", "xp": 10}]
		}]}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Build(sp, Options{Style: style.StyleLang, Dir: dir})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	b, err := book.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	assertClean(t, b, res.Findings)
	// templated title from the spec id
	if got := b.Chapters[0].Quests()[0].ID(); got != "7B70010300010000" {
		t.Errorf("quest id = %s", got)
	}
}

// --- helpers ------------------------------------------------------------

func assertClean(t *testing.T, b *book.Book, warns []gates.Finding) {
	t.Helper()
	lint := gates.LintBook(b)
	for _, f := range gates.HardFindings(lint) {
		t.Errorf("hard lint finding: %s", f)
	}
	geo := layout.CheckBook(b)
	for _, f := range gates.HardFindings(geo) {
		t.Errorf("hard layout finding: %s", f)
	}
	// The result's WARN list must match what the gates say now.
	if len(warns) != len(lint)+len(geo)-countHard(lint)-countHard(geo) {
		t.Errorf("result findings = %d, gates report %d warns", len(warns), len(lint)+len(geo)-countHard(lint)-countHard(geo))
	}
}

func countHard(fs []gates.Finding) int {
	n := 0
	for _, f := range fs {
		if f.Severity == gates.Hard {
			n++
		}
	}
	return n
}

func assertSameTree(t *testing.T, a, b string) {
	t.Helper()
	entriesA, err := walkTree(t, a)
	if err != nil {
		t.Fatal(err)
	}
	entriesB, err := walkTree(t, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(entriesA) != len(entriesB) {
		t.Fatalf("file counts differ: %d vs %d", len(entriesA), len(entriesB))
	}
	for rel, dataA := range entriesA {
		dataB, ok := entriesB[rel]
		if !ok {
			t.Fatalf("file %s missing in second build", rel)
		}
		if string(dataA) != string(dataB) {
			t.Fatalf("file %s differs between reruns (goldens must be byte-identical)", rel)
		}
	}
}

func walkTree(t *testing.T, dir string) (map[string][]byte, error) {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = data
		return nil
	})
	return out, err
}

func nodeID(t *testing.T, q book.Quest, list string, index int) string {
	t.Helper()
	v, ok := q.Doc().Get(list)
	if !ok {
		t.Fatalf("quest has no %s", list)
	}
	items := v.(*snbt.List)
	comp := items.Items[index].Value.(*snbt.Compound)
	fv, ok := comp.Get("id")
	if !ok {
		t.Fatalf("object has no id")
	}
	return fv.(*snbt.Scalar).Text()
}

func findChoiceReward(t *testing.T, b *book.Book) int64 {
	t.Helper()
	for _, c := range b.Chapters {
		for _, q := range c.Quests() {
			for _, r := range q.Rewards() {
				if r.Type() != "choice" {
					continue
				}
				raw, _ := r.TableID()
				// raw is a decimal long with L suffix
				raw = strings.TrimSuffix(raw, "L")
				var v int64
				for i := 0; i < len(raw); i++ {
					v = v*10 + int64(raw[i]-'0')
				}
				return v
			}
		}
	}
	t.Fatal("no choice reward found")
	return 0
}
