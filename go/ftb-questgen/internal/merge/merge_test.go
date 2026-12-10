package merge

// The M5 acceptance (PLAN §7 M5, rewards epic ftb-ques-4vq.4), against the
// committed fixtures: one command merges a donor book into a copy of the
// real target book — CRLF preserved, group reused by title, order_index
// bumped, data.snbt untouched, backup written, re-merge refused, refuses
// while the bridge port answers, table-aware copy/reuse/collision, the
// merged result lints clean (R1–R13) incl. R8, and the whole run is
// deterministic.

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/gates"
	"ftb-questgen/internal/layout"
)

func fixture(name string) string {
	return filepath.Join("..", "..", "testdata", "books", "merge", name)
}

func fixedNow() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

// run is Run with the fixed clock; t is fatal on error unless wantErr.
func run(t *testing.T, opts Options) (Result, error) {
	t.Helper()
	if opts.Now == nil {
		opts.Now = fixedNow
	}
	return Run(opts)
}

func lintHards(t *testing.T, dir string) []gates.Finding {
	t.Helper()
	findings, err := gates.LintDir(dir)
	if err != nil {
		t.Fatalf("lint %s: %v", dir, err)
	}
	b, err := book.Load(dir)
	if err != nil {
		t.Fatalf("load %s: %v", dir, err)
	}
	return gates.HardFindings(append(findings, layout.CheckBook(b)...))
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestMergeCRLFHost is the headline acceptance: the CRLF target book merged
// with the qid donor — untouched files byte-identical, data.snbt untouched,
// CRLF everywhere merge touched, order bumped, backup written outside the
// book, merged result lints clean.
func TestMergeCRLFHost(t *testing.T) {
	out := filepath.Join(t.TempDir(), "merged")
	res, err := run(t, Options{
		Book:  fixture("host-crlf-tables"),
		Donor: fixture("donor-reuse"),
		Out:   out,
		Seed:  "",
	})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}

	// --- untouched files byte-identical ----------------------------------
	bookDir := fixture("host-crlf-tables")
	for _, rel := range []string{"data.snbt", "chapters/welcome.snbt"} {
		if string(read(t, filepath.Join(out, rel))) != string(read(t, filepath.Join(bookDir, rel))) {
			t.Errorf("%s changed — untouched files must stay byte-identical", rel)
		}
	}
	if data := read(t, filepath.Join(out, "data.snbt")); strings.Contains(string(data), "merged") || len(data) == 0 {
		t.Error("data.snbt must be a byte-identical passthrough")
	}

	// --- CRLF preserved on touched files ----------------------------------
	for _, rel := range []string{"chapter_groups.snbt", "lang/en_us.snbt", "chapters/kit_user.snbt"} {
		data := read(t, filepath.Join(out, rel))
		if !strings.Contains(string(data), "\r\n") {
			t.Errorf("%s lost CRLF — a CRLF book's touched files converge to CRLF", rel)
		}
		if strings.Contains(string(data), "\n") && !strings.Contains(string(data), "\r\n") {
			t.Errorf("%s has bare LF", rel)
		}
	}

	// --- order_index bumped (0 <= 0 → 1) -----------------------------------
	merged, err := book.Load(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range merged.Chapters {
		if stem := strings.TrimSuffix(c.Filename, ".snbt"); stem == "kit_user" {
			if o, ok := c.Order(); !ok || o != 1 {
				t.Errorf("merged chapter order_index = %d (%v), want 1 (bumped)", o, ok)
			}
		}
	}

	// --- backup written OUTSIDE the book ------------------------------------
	if res.Backup == "" {
		t.Fatal("no backup recorded")
	}
	if filepath.Dir(res.Backup) != filepath.Dir(out) {
		t.Errorf("backup %s must be a sibling of %s", res.Backup, out)
	}
	want := "merged.pre-merge-20260102-030405"
	if got := filepath.Base(res.Backup); got != want {
		t.Errorf("backup name = %q, want %q (UTC stamp)", got, want)
	}
	if _, err := os.Stat(filepath.Join(res.Backup, "chapter_groups.snbt")); err != nil {
		t.Errorf("backup must hold the pre-merge chapter_groups.snbt: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.Backup, "lang", "en_us.snbt")); err != nil {
		t.Errorf("backup must hold the pre-merge lang file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.Backup, "chapters", "kit_user.snbt")); err != nil {
		t.Errorf("backup must hold the donor chapter (provenance): %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.Backup, "data.snbt")); err == nil {
		t.Errorf("backup must not contain data.snbt — merge never writes or backs it up")
	}

	// --- the merged result lints clean (R1–R13) ------------------------------
	if hards := lintHards(t, out); len(hards) > 0 {
		t.Errorf("merged book has hard findings: %v", hards)
	}

	// --- tables: kit reused (same id, same content), orphan dropped ---------
	if len(res.TablesCopied) != 0 {
		t.Errorf("tables copied = %v, want none (the donor's kit matches the host's)", res.TablesCopied)
	}
	if len(res.TablesReused) != 1 || res.TablesReused[0] != "kit" {
		t.Errorf("tables reused = %v, want [kit]", res.TablesReused)
	}
	if len(res.TablesDropped) != 1 || res.TablesDropped[0] != "orphan_crate" {
		t.Errorf("tables dropped = %v, want [orphan_crate]", res.TablesDropped)
	}

	// --- re-merge refused -----------------------------------------------------
	_, err = run(t, Options{Book: bookDir, Donor: fixture("donor-reuse"), Out: out})
	if err == nil || !strings.Contains(err.Error(), "twice is refused") {
		t.Errorf("re-merge error = %v, want a clear re-merge refusal", err)
	}
}

// TestMergeGroupReuseByTitle: the donor group whose title matches the host's
// "GETTING STARTED" joins the host group; the donor group is not added.
func TestMergeGroupReuseByTitle(t *testing.T) {
	out := filepath.Join(t.TempDir(), "merged")
	res, err := run(t, Options{
		Book:  fixture("host-crlf-tables"),
		Donor: fixture("donor-group-reuse"),
		Out:   out,
	})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if len(res.GroupsAdded) != 0 {
		t.Errorf("groups added = %v, want none (reuse by title)", res.GroupsAdded)
	}
	if len(res.GroupsReused) != 1 {
		t.Fatalf("groups reused = %v, want one", res.GroupsReused)
	}
	if res.GroupsReused[0] != [2]string{"7B71000100000001", "1A1A1A1A1A1A1A1A"} {
		t.Errorf("groups reused = %v, want donor 7B71…01 → host 1A1A…1A", res.GroupsReused)
	}
	merged, err := book.Load(out)
	if err != nil {
		t.Fatal(err)
	}
	joined := false
	for _, c := range merged.Chapters {
		if strings.TrimSuffix(c.Filename, ".snbt") == "joiner" && c.Group() == "1A1A1A1A1A1A1A1A" {
			joined = true
		}
	}
	if !joined {
		t.Error("the merged chapter must carry the reused host group id")
	}
	// The host's group list is unchanged; its lang title key stays the
	// host's (existing keys win).
	data := string(read(t, filepath.Join(out, "lang", "en_us.snbt")))
	if !strings.Contains(data, `chapter_group.1A1A1A1A1A1A1A1A.title: "GETTING STARTED"`) {
		t.Error("the host group's title key must survive unchanged")
	}
	if strings.Contains(data, "getting started!") {
		t.Error("the donor group title must not clobber the host's (existing keys win)")
	}
	if hards := lintHards(t, out); len(hards) > 0 {
		t.Errorf("merged book has hard findings: %v", hards)
	}
}

// TestMergeTableCollision: same table id, different content — a hard error
// naming the table; the out dir is never created on a refusal.
func TestMergeTableCollision(t *testing.T) {
	out := filepath.Join(t.TempDir(), "never-created")
	_, err := run(t, Options{
		Book:  fixture("host-crlf-tables"),
		Donor: fixture("donor-collision"),
		Out:   out,
	})
	if err == nil {
		t.Fatal("merge must refuse on a table id/content collision")
	}
	for _, want := range []string{"2297E2492DE046DA", "differ in content", "never re-ids or overwrites"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("collision error %q misses %q", err, want)
		}
	}
	if _, serr := os.Stat(out); !os.IsNotExist(serr) {
		t.Errorf("out dir was created on a refusal: %v", serr)
	}
}

// TestMergeForeignRestamp: the seeded sha256 path — deterministic ids, lang
// keys re-keyed, table long untouched (uids are never restamped).
func TestMergeForeignRestamp(t *testing.T) {
	out := filepath.Join(t.TempDir(), "merged")
	res, err := run(t, Options{
		Book:  fixture("host-crlf-tables"),
		Donor: fixture("donor-foreign"),
		Out:   out,
		Seed:  "fixture",
	})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	merged, err := book.Load(out)
	if err != nil {
		t.Fatal(err)
	}

	// Every id in the merged chapter is a seeded restamp of the donor's.
	want := map[string]string{}
	for _, old := range []string{"5C2B54A950662844", "5C2B54A950662845", "5C2B54A950662846",
		"5C2B54A950662847", "5C2B54A950662848", "5C2B54A950662849", "5C2B54A95066284A"} {
		want[old] = restampHex(old, "fixture")
	}
	found := map[string]bool{}
	for _, c := range merged.Chapters {
		if strings.TrimSuffix(c.Filename, ".snbt") != "cool_mod" {
			continue
		}
		if c.ID() != want["5C2B54A950662844"] {
			t.Errorf("chapter id = %s, want seeded restamp %s", c.ID(), want["5C2B54A950662844"])
		}
		if c.Group() != want["5C2B54A950662845"] {
			t.Errorf("group = %s, want %s", c.Group(), want["5C2B54A950662845"])
		}
		for _, q := range c.Quests() {
			found[q.ID()] = true
		}
	}
	for _, id := range []string{"5C2B54A950662846", "5C2B54A950662849"} {
		if !found[want[id]] {
			t.Errorf("quest id %s not restamped as expected", want[id])
		}
	}

	// Lang keys follow the remap; the table long survives verbatim.
	lang := string(read(t, filepath.Join(out, "lang", "en_us.snbt")))
	if !strings.Contains(lang, "chapter."+want["5C2B54A950662844"]+".title") {
		t.Error("donor chapter title key must be re-keyed to the restamped id")
	}
	if strings.Contains(lang, "5C2B54A950662844") {
		t.Error("a donor id must not survive restamping anywhere in lang")
	}
	ch := read(t, filepath.Join(out, "chapters", "cool_mod.snbt"))
	if !strings.Contains(string(ch), "table_id: 2492709722703021786L") {
		t.Error("table_id long must survive the restamp — uids are never restamped")
	}
	// The referenced table resolves through the host's kit file (R8 clean).
	if hards := lintHards(t, out); len(hards) > 0 {
		t.Errorf("merged book has hard findings: %v", hards)
	}
	_ = res

	// Determinism: the same seed yields a byte-identical tree; another seed
	// yields different ids.
	again := filepath.Join(t.TempDir(), "again")
	if _, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: fixture("donor-foreign"), Out: again, Seed: "fixture"}); err != nil {
		t.Fatal(err)
	}
	assertSameTree(t, again, out)
	other := filepath.Join(t.TempDir(), "other")
	if _, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: fixture("donor-foreign"), Out: other, Seed: "other-seed"}); err != nil {
		t.Fatal(err)
	}
	o1, o2 := read(t, filepath.Join(out, "chapters", "cool_mod.snbt")), read(t, filepath.Join(other, "chapters", "cool_mod.snbt"))
	if string(o1) == string(o2) {
		t.Error("different seeds must restamp differently")
	}
}

// TestMergeForeignNeedsSeed: an unseeded foreign donor is refused — merge
// must be deterministic (AGENTS.md #5).
func TestMergeForeignNeedsSeed(t *testing.T) {
	_, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: fixture("donor-foreign"), Out: filepath.Join(t.TempDir(), "x")})
	if err == nil || !strings.Contains(err.Error(), "--seed") {
		t.Errorf("error = %v, want a --seed refusal for a foreign donor", err)
	}
}

// TestMergeQIDKeepsIDs: the qid donor's ids are already correct for their
// slots, so the conservative renumbering keeps them (identity remap) — a
// re-merge after a target-side wipe would re-attach to the same progress.
func TestMergeQIDKeepsIDs(t *testing.T) {
	out := filepath.Join(t.TempDir(), "merged")
	if _, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: fixture("donor-reuse"), Out: out}); err != nil {
		t.Fatal(err)
	}
	merged, err := book.Load(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range merged.Chapters {
		if strings.TrimSuffix(c.Filename, ".snbt") != "kit_user" {
			continue
		}
		if c.ID() != "7B72010200000001" || c.Group() != "7B72000100000001" {
			t.Errorf("qid ids must be kept: chapter %s group %s", c.ID(), c.Group())
		}
		for _, q := range c.Quests() {
			if q.ID() != "7B72010300010000" {
				t.Errorf("qid quest id must be kept, got %s", q.ID())
			}
		}
	}
	// The remap was the identity for every id on the scheme.
	_, remap, err := transformChapters([]*donorChapter{{
		Stem:     "kit_user",
		Filename: "kit_user",
		Doc:      mustDoc(t, fixture("donor-reuse"), "kit_user"),
	}}, mustDonor(t, fixture("donor-reuse")), "")
	if err != nil {
		t.Fatal(err)
	}
	for old, new := range remap {
		if old != new {
			t.Errorf("conservative renumbering changed %s -> %s (already-correct ids are kept)", old, new)
		}
	}
}

// TestMergeRefusesWhileBridgeAnswers: PLAN §4 — an open bridge port (a local
// listener is the fake bridge) or a fresh runtime.json means the client is
// running; Force overrides; a stale runtime.json with a closed port does not.
func TestMergeRefusesWhileBridgeAnswers(t *testing.T) {
	// The instance layout: <mc>/config/ftbquests/quests + bridge config.
	mc := t.TempDir()
	bookDir := filepath.Join(mc, "config", "ftbquests", "quests")
	if err := copyTree(fixture("host-crlf-tables"), bookDir); err != nil {
		t.Fatal(err)
	}

	// 1. an open port → refuse, even though runtime.json is stale
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	writeRuntime(t, filepath.Join(mc, "config", "ftbquests-bridge", "runtime.json"), port)
	old, _ := time.Parse(time.RFC3339, "2020-01-01T00:00:00Z")
	staleRuntime(t, filepath.Join(mc, "config", "ftbquests-bridge", "runtime.json"), old)

	out := filepath.Join(t.TempDir(), "out")
	_, err = run(t, Options{Book: bookDir, Donor: fixture("donor-reuse"), Out: out})
	if err == nil || !strings.Contains(err.Error(), "bridge port") {
		t.Errorf("open-port error = %v, want a live-client refusal", err)
	}
	if _, serr := os.Stat(out); !os.IsNotExist(serr) {
		t.Error("nothing may be written on a live refusal")
	}
	if _, err := run(t, Options{Book: bookDir, Donor: fixture("donor-reuse"), Out: out, Force: true}); err != nil {
		t.Errorf("Force must override the live refusal: %v", err)
	}

	// 2. a fresh runtime.json (port closed) → refuse on freshness alone
	os.Remove(out)
	if err := os.RemoveAll(out); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(mc, "config", "ftbquests-bridge", "runtime.json")
	writeRuntime(t, fresh, 1) // port 1 is closed in tests; freshness carries it
	_, err = run(t, Options{Book: bookDir, Donor: fixture("donor-reuse"), Out: filepath.Join(t.TempDir(), "out2")})
	if err == nil || !strings.Contains(err.Error(), "runtime.json was written") {
		t.Errorf("fresh-runtime.json error = %v, want a live-client refusal", err)
	}

	// 3. a stale runtime.json with a closed port → proceed
	staleRuntime(t, fresh, old)
	if _, err := run(t, Options{Book: bookDir, Donor: fixture("donor-reuse"), Out: filepath.Join(t.TempDir(), "out3")}); err != nil {
		t.Errorf("stale runtime.json + closed port must merge: %v", err)
	}

	// 4. no runtime.json anywhere → proceed
	os.RemoveAll(filepath.Join(mc, "config", "ftbquests-bridge"))
	if _, err := run(t, Options{Book: bookDir, Donor: fixture("donor-reuse"), Out: filepath.Join(t.TempDir(), "out4")}); err != nil {
		t.Errorf("no bridge config must merge: %v", err)
	}
}

// TestMergeDeterministic: same inputs ⇒ byte-identical merged tree.
func TestMergeDeterministic(t *testing.T) {
	a := filepath.Join(t.TempDir(), "a")
	b := filepath.Join(t.TempDir(), "b")
	for _, out := range []string{a, b} {
		if _, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: fixture("donor-reuse"), Out: out}); err != nil {
			t.Fatal(err)
		}
	}
	assertSameTree(t, a, b)
}

// TestMergeBackupSuffixOnCollision: two merges in the same second get -2,
// -3, … so the backup never collides (§6.9). The realistic path is two
// different donors merged into the same out book one after another.
func TestMergeBackupSuffixOnCollision(t *testing.T) {
	out := filepath.Join(t.TempDir(), "merged")
	if _, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: fixture("donor-reuse"), Out: out}); err != nil {
		t.Fatal(err)
	}
	res, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: fixture("donor-group-reuse"), Out: out})
	if err != nil {
		t.Fatalf("second merge (a different donor into the same book): %v", err)
	}
	want := "merged.pre-merge-20260102-030405-2"
	if got := filepath.Base(res.Backup); got != want {
		t.Errorf("backup name = %q, want %q (numeric suffix on collision)", got, want)
	}
}

// TestMergeRefusesOutEqualsBook: the target is never written in place.
func TestMergeRefusesOutEqualsBook(t *testing.T) {
	_, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: fixture("donor-reuse"), Out: fixture("host-crlf-tables")})
	if err == nil || !strings.Contains(err.Error(), "never written in place") {
		t.Errorf("error = %v, want the in-place refusal", err)
	}
}

// TestMergeDryRun: the plan is reported, nothing is written.
func TestMergeDryRun(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dry")
	res, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: fixture("donor-reuse"), Out: out, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Backup != "" {
		t.Error("dry run must not record a backup")
	}
	if _, serr := os.Stat(out); !os.IsNotExist(serr) {
		t.Errorf("dry run wrote %s", out)
	}
}
