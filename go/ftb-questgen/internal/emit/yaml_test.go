package emit

import (
	"os"
	"path/filepath"
	"testing"

	"ftb-questgen/internal/spec"
	"ftb-questgen/internal/style"
)

// TestYAMLTwinBuildsIdentically is the M8 acceptance's YAML proof: the
// YAML twin of the pinned 20-quest spec builds byte-identically to its
// JSON twin (same module ⇒ same qids; the YAML tree runs through the one
// decoder, so the built model cannot differ).
func TestYAMLTwinBuildsIdentically(t *testing.T) {
	ydata, err := os.ReadFile(filepath.Join("..", "..", "testdata", "specs", "twenty_quests.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	ysp, err := spec.DecodeYAML(ydata)
	if err != nil {
		t.Fatalf("YAML twin does not decode: %v", err)
	}
	for _, st := range []style.Kind{style.StyleLang, style.StyleInline} {
		jsonTree := t.TempDir()
		yamlTree := t.TempDir()
		if _, err := Build(pinnedSpec(t), Options{Module: 0x70, Style: st, Locale: "en_us", Dir: jsonTree}); err != nil {
			t.Fatal(err)
		}
		if _, err := Build(ysp, Options{Module: 0x70, Style: st, Locale: "en_us", Dir: yamlTree}); err != nil {
			t.Fatalf("YAML build: %v", err)
		}
		assertSameTree(t, yamlTree, jsonTree)
	}
}

// TestYAMLRewardCurveBuildsIdentically: the 4vq.6 symmetry spec's twin
// builds byte-identically too — a policy-reviewed spec can be shipped in
// either format.
func TestYAMLRewardCurveBuildsIdentically(t *testing.T) {
	jdata, err := os.ReadFile(filepath.Join("..", "..", "testdata", "specs", "reward_curve.json"))
	if err != nil {
		t.Fatal(err)
	}
	ydata, err := os.ReadFile(filepath.Join("..", "..", "testdata", "specs", "reward_curve.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	jsp, err := spec.Decode(jdata)
	if err != nil {
		t.Fatal(err)
	}
	ysp, err := spec.DecodeYAML(ydata)
	if err != nil {
		t.Fatal(err)
	}
	jsonTree, yamlTree := t.TempDir(), t.TempDir()
	if _, err := Build(jsp, Options{Module: 0x70, Style: style.StyleLang, Locale: "en_us", Dir: jsonTree}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(ysp, Options{Module: 0x70, Style: style.StyleLang, Locale: "en_us", Dir: yamlTree}); err != nil {
		t.Fatal(err)
	}
	assertSameTree(t, yamlTree, jsonTree)
}
