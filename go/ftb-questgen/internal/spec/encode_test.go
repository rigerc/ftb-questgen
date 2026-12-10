package spec

// Encode tests. The pinned fixture is hand-formatted (inline objects, so
// its bytes are not a marshaler's output); the contract Encode must hold
// is therefore: decode → encode → decode yields an equal model, Encode is
// deterministic, and its normalized output is pinned by a golden so any
// field-order or shape drift is visible. The scale goldens (gen, §8/§10)
// re-emit one spec three times and diff the bytes — these properties are
// what make that meaningful.

import (
	"bytes"

	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

var update = flag.Bool("update", false, "regenerate the spec-encode golden")

func pinnedSpecData(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../testdata/specs/twenty_quests.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decodePinned(t *testing.T) *Spec {
	t.Helper()
	sp, err := Decode(pinnedSpecData(t))
	if err != nil {
		t.Fatalf("decode pinned spec: %v", err)
	}
	return sp
}

// TestEncodeDecodeRoundTrip: decode → encode → decode gives an equal
// model (every decoded field survives the encoder).
func TestEncodeDecodeRoundTrip(t *testing.T) {
	sp := decodePinned(t)
	first, err := Encode(sp)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	sp2, err := Decode(first)
	if err != nil {
		t.Fatalf("re-decode: %v", err)
	}
	if !reflect.DeepEqual(sp, sp2) {
		t.Error("decode(encode(decode(file))) != decode(file)")
	}
	second, err := Encode(sp2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Error("encode(decode(encode)) != encode — the encoder is not a fixed point")
	}
}

// TestEncodeDeterministic: two encodes of the same model are byte-equal
// (no map-order output, AGENTS.md #5).
func TestEncodeDeterministic(t *testing.T) {
	sp := decodePinned(t)
	a, err := Encode(sp)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Encode(sp)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Error("two encodes differ")
	}
}

// TestEncodeGolden pins the normalized encoding of the pinned spec (field
// order, item forms, module/locale shapes). Regenerate with:
//
//	go test ./internal/spec -run TestEncodeGolden -update
func TestEncodeGolden(t *testing.T) {
	sp := decodePinned(t)
	out, err := Encode(sp)
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("..", "..", "testdata", "golden", "spec", "encode.json")
	if *update {
		if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, out, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden: %v (run with -update to create)", err)
	}
	if !bytes.Equal(out, want) {
		t.Errorf("encoded spec differs from golden\n--- golden\n%s\n--- encoded\n%s", want, out)
	}
}

// TestEncodePinsModuleAndLocale: the generated-spec fields the CLI sets
// round-trip; a module decoded from the "0x70" string form re-encodes as
// its number (both decode back the same).
func TestEncodePinsModuleAndLocale(t *testing.T) {
	sp := decodePinned(t)
	out, err := Encode(sp)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"module": 112`, `"locale": "en_us"`, `"schema": "questgen-spec/1"`} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("encoded spec lost %s", want)
		}
	}
}

// TestItemRefs pins what the item check reads: task items (both forms),
// reward items, table-entry items and icons, sorted and de-duplicated.
func TestItemRefs(t *testing.T) {
	sp := decodePinned(t)
	refs := ItemRefs(sp)
	for _, want := range []string{
		"examplemod:raw_ore",       // task item (chapter 1's first quest)
		"examplemod:ore_ingot",     // table entry item
		"minecraft:rotten_flesh",   // table icon
		"minecraft:diamond",        // reward item (object form)
		"examplemod:machine_frame", // chapter icon (chapter 2)
	} {
		if !containsString(refs, want) {
			t.Errorf("ItemRefs missing %q: %v", want, refs)
		}
	}
	if !sortedStrings(refs) {
		t.Errorf("ItemRefs not sorted: %v", refs)
	}
}

func containsString(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func sortedStrings(xs []string) bool {
	for i := 1; i < len(xs); i++ {
		if xs[i-1] > xs[i] {
			return false
		}
	}
	return true
}
