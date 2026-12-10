package merge

// Table-aware merge semantics (rewards epic ftb-ques-4vq.4), beyond the
// headline run: content comparison is semantic (parsed, canonical) not
// byte-wise; a target-only reference resolves without copying anything; a
// dangling reference (neither donor nor target) refuses; unreferenced donor
// tables are dropped and reported; the copied file lands byte-identical.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMergeTableCopyIDPreserving: a referenced donor table the target lacks
// is copied in with its own id, byte-identical, and R8 stays clean.
func TestMergeTableCopyIDPreserving(t *testing.T) {
	// donor-collision's kit table content differs from the host's — point
	// it at a target WITHOUT a table instead (host-crlf has none).
	out := filepath.Join(t.TempDir(), "merged")
	res, err := run(t, Options{
		Book:  filepath.Join("..", "..", "testdata", "books", "host-crlf"),
		Donor: fixture("donor-reuse"),
		Out:   out,
	})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if len(res.TablesCopied) != 1 || res.TablesCopied[0] != filepath.Join("reward_tables", "kit.snbt") {
		t.Fatalf("tables copied = %v, want [reward_tables/kit.snbt]", res.TablesCopied)
	}
	src := read(t, filepath.Join("..", "..", "testdata", "books", "merge", "donor-reuse", "reward_tables", "kit.snbt"))
	if string(read(t, filepath.Join(out, "reward_tables", "kit.snbt"))) != string(src) {
		t.Error("the copied table must land byte-identical (untouched file)")
	}
	if hards := lintHards(t, out); len(hards) > 0 {
		t.Errorf("merged book has hard findings: %v", hards)
	}
}

// TestMergeTableTargetOnlyReference: a donor chapter may reference a table
// that only the TARGET carries — the donor's own R8 fires in isolation but
// the merge resolves it; nothing is copied.
func TestMergeTableTargetOnlyReference(t *testing.T) {
	// donor-foreign references the host's kit table (2492709722703021786)
	// and carries no reward_tables dir of its own.
	if _, err := os.Stat(filepath.Join(fixture("donor-foreign"), "reward_tables")); !os.IsNotExist(err) {
		t.Fatal("donor-foreign must not carry reward_tables for this test")
	}
	out := filepath.Join(t.TempDir(), "merged")
	res, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: fixture("donor-foreign"), Out: out, Seed: "fixture"})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if len(res.TablesCopied) != 0 {
		t.Errorf("tables copied = %v, want none — the reference is target-only", res.TablesCopied)
	}
	if hards := lintHards(t, out); len(hards) > 0 {
		t.Errorf("merged book has hard findings: %v", hards)
	}
}

// TestMergeTableDanglingReference: a table_id neither side carries is a
// hard error naming the long.
func TestMergeTableDanglingReference(t *testing.T) {
	donor := t.TempDir()
	if err := copyTree(fixture("donor-foreign"), donor); err != nil {
		t.Fatal(err)
	}
	// Rewire the donor's table long to one nothing carries: patch the file
	// text (a test fixture, not a parser exercise).
	chPath := filepath.Join(donor, "chapters", "cool_mod.snbt")
	data := read(t, chPath)
	patched := strings.Replace(string(data), "2492709722703021786", "1234567890123456789", 1)
	if patched == string(data) {
		t.Fatal("patch failed")
	}
	if err := os.WriteFile(chPath, []byte(patched), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: donor, Out: filepath.Join(t.TempDir(), "x"), Seed: "fixture"})
	if err == nil || !strings.Contains(err.Error(), "neither the donor nor the target carries") || !strings.Contains(err.Error(), "1234567890123456789") {
		t.Errorf("error = %v, want the dangling-table refusal", err)
	}
}

// TestMergeDropsUnreferencedTables: the donor's unreferenced tables do not
// travel with the merge — dropped and reported (and the merged book still
// lints clean).
func TestMergeDropsUnreferencedTables(t *testing.T) {
	out := filepath.Join(t.TempDir(), "merged")
	res, err := run(t, Options{Book: fixture("host-crlf-tables"), Donor: fixture("donor-reuse"), Out: out})
	if err != nil {
		t.Fatal(err)
	}
	if _, serr := os.Stat(filepath.Join(out, "reward_tables", "orphan_crate.snbt")); !os.IsNotExist(serr) {
		t.Error("orphan_crate.snbt must not be copied — nothing references it")
	}
	found := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "orphan_crate") && strings.Contains(w, "dropped unreferenced donor table") {
			found = true
		}
	}
	if !found {
		t.Errorf("the drop must be reported, warnings = %v", res.Warnings)
	}
	if hards := lintHards(t, out); len(hards) > 0 {
		t.Errorf("merged book has hard findings: %v", hards)
	}
}

// TestMergeTableContentComparisonIsSemantic: same id, same parsed content,
// different bytes (key order) → REUSE, proving the comparison runs through
// the canonical writer rather than diffing bytes.
func TestMergeTableContentComparisonIsSemantic(t *testing.T) {
	target := t.TempDir()
	if err := copyTree(fixture("host-crlf-tables"), target); err != nil {
		t.Fatal(err)
	}
	// The host's kit file has alphabetical keys; the donor's has a different
	// byte form of the same content (fixture design).
	hostKit := read(t, filepath.Join(fixture("host-crlf-tables"), "reward_tables", "kit.snbt"))
	donorKit := read(t, filepath.Join(fixture("donor-reuse"), "reward_tables", "kit.snbt"))
	if string(hostKit) == string(donorKit) {
		t.Fatal("fixture design broken: the two kit files must differ in bytes")
	}
	ts, err := planTables([]*transformedChapter{{
		Name: "kit_user",
		Doc:  mustDoc(t, fixture("donor-reuse"), "kit_user"),
	}}, mustDonor(t, fixture("host-crlf-tables")), mustDonor(t, fixture("donor-reuse")))
	if err != nil {
		t.Fatal(err)
	}
	if len(ts.Reuse) != 1 || len(ts.Copy) != 0 || len(ts.Drop) != 1 {
		t.Errorf("plan = reuse %v copy %v drop %v, want reuse {kit}, drop {orphan_crate}", ts.Reuse, ts.Copy, ts.Drop)
	}
}
