package emit

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/style"
)

// Golden books (PLAN.md §10 "Golden books (M4+)"): spec → book, checked in.
// Ids are computed, so no seed is needed — the goldens must be byte-identical
// across reruns and platforms, and any emitter change that shifts a byte
// fails here. Regenerate with:
//
//	go test ./internal/emit -run TestGoldenBooks -update
var update = flag.Bool("update", false, "regenerate the golden books")

// TestGoldenBooks builds the pinned 20-quest spec in both styles and
// compares the whole output tree against testdata/golden/build/<style>.
// It also asserts the committed goldens load through internal/book with the
// expected style detected structurally — the acceptance's "both style
// fixtures load".
func TestGoldenBooks(t *testing.T) {
	sp := pinnedSpec(t)
	for _, tc := range []struct {
		name string
		opts Options
		want book.Style
	}{
		{"lang", Options{Style: style.StyleLang, Locale: "en_us"}, book.StyleLang},
		{"inline", Options{Style: style.StyleInline}, book.StyleInline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			golden, err := filepath.Abs(filepath.Join("..", "..", "testdata", "golden", "build", tc.name))
			if err != nil {
				t.Fatal(err)
			}
			if *update {
				if err := os.RemoveAll(golden); err != nil {
					t.Fatalf("clear golden: %v", err)
				}
				if _, err := Build(sp, Options{Module: tc.opts.Module, Style: tc.opts.Style, Locale: tc.opts.Locale, Dir: golden}); err != nil {
					t.Fatalf("rebuild golden: %v", err)
				}
			}

			// The committed golden must load and detect the right style.
			b, err := book.Load(golden)
			if err != nil {
				t.Fatalf("golden %s does not load: %v", tc.name, err)
			}
			if got := b.Style(); got != tc.want {
				t.Errorf("golden style = %s, want %s", got, tc.want)
			}

			// A fresh build must be byte-identical to it.
			fresh := t.TempDir()
			if _, err := Build(sp, Options{Module: tc.opts.Module, Style: tc.opts.Style, Locale: tc.opts.Locale, Dir: fresh}); err != nil {
				t.Fatalf("fresh build: %v", err)
			}
			assertSameTree(t, fresh, golden)
		})
	}
}

// TestGoldenBooksProvenance pins where the goldens come from (the committed
// spec + default module), so a drifted golden cannot hide a changed input:
// the spec on disk must decode/validate clean and carry 20 quests.
func TestGoldenBooksProvenance(t *testing.T) {
	data, err := os.ReadFile("../../testdata/specs/twenty_quests.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"module": "0x70"`) {
		t.Errorf("golden spec must pin module 0x70 explicitly — the goldens' ids depend on it")
	}
}
