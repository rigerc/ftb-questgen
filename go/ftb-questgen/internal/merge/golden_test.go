package merge

// The golden merge (PLAN §10 "Golden books (M4+)"): the CRLF target book
// (host-crlf) merged with M4's committed golden donor (build/lang) — the
// acceptance's exact pairing. The whole merged tree is checked in at
// testdata/golden/merge/lang and must be byte-identical across reruns; the
// backup directory is OUTSIDE the merged tree and asserted separately.
// Regenerate with:
//
//	go test ./internal/merge -run TestGoldenMerge -update
//
// The merged result must lint clean (R1–R13, incl. R8) — the test reloads
// the committed golden and gates it, so a drift that breaks the book fails
// even when the bytes were re-pinned.

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/gates"
)

// Regenerate the committed golden with: go test ./internal/merge -update
var update = flag.Bool("update", false, "regenerate the golden merge")

func TestGoldenMerge(t *testing.T) {
	golden, err := filepath.Abs(filepath.Join("..", "..", "testdata", "golden", "merge", "lang"))
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.RemoveAll(golden); err != nil {
			t.Fatalf("clear golden: %v", err)
		}
	}

	fresh := filepath.Join(t.TempDir(), "merged")
	res, err := run(t, Options{
		Book:  filepath.Join("..", "..", "testdata", "books", "host-crlf"),
		Donor: filepath.Join("..", "..", "testdata", "golden", "build", "lang"),
		Out:   fresh,
	})
	if err != nil {
		t.Fatalf("merge: %v\nwarnings: %v", err, res.Warnings)
	}
	if *update {
		if err := copyTree(fresh, golden); err != nil {
			t.Fatalf("rebuild golden: %v", err)
		}
	}

	// The committed golden must load, detect lang style, and lint clean.
	committed, err := book.Load(golden)
	if err != nil {
		t.Fatalf("golden does not load: %v", err)
	}
	if got := committed.Style(); got != book.StyleLang {
		t.Errorf("golden style = %s, want lang", got)
	}
	if hards := gates.HardFindings(gates.LintBook(committed)); len(hards) > 0 {
		t.Errorf("committed golden has hard findings: %v", hards)
	}
	// A fresh run must be byte-identical to it.
	assertSameTree(t, fresh, golden)

	// Contract spot-checks against the result (not the golden):
	// CRLF preserved, both donor groups added, order bumped, tables copied.
	for _, rel := range []string{"chapter_groups.snbt", "lang/en_us.snbt"} {
		if !bytes.Contains(read(t, filepath.Join(fresh, rel)), []byte("\r\n")) {
			t.Errorf("%s lost CRLF", rel)
		}
	}
	if len(res.GroupsAdded) != 2 {
		t.Errorf("groups added = %v, want the donor's two module groups", res.GroupsAdded)
	}
	for _, c := range res.Chapters {
		if !strings.Contains(c, "chapters"+string(filepath.Separator)) {
			t.Errorf("merged chapter path %q unexpected", c)
		}
	}
	if len(res.TablesCopied) != 3 {
		t.Errorf("tables copied = %v, want the donor's three tables", res.TablesCopied)
	}
	if res.LangKeysAdded == 0 {
		t.Error("donor lang keys must merge into the host lang file")
	}
}
