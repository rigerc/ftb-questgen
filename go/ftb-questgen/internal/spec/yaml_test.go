package spec

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func twinPaths(t *testing.T) (jsonPath, yamlPath string) {
	t.Helper()
	return filepath.Join("..", "..", "testdata", "specs", "twenty_quests.json"),
		filepath.Join("..", "..", "testdata", "specs", "twenty_quests.yaml")
}

// TestDecodeYAMLJSONSymmetry is the M8 acceptance: the YAML twin of the
// pinned 20-quest spec decodes to the SAME model as its JSON twin —
// validation identical, and (internal/emit's TestYAMLTwinBuildsIdentically)
// building both is byte-identical, because the YAML tree is converted to
// JSON values and runs through the ONE decoder.
func TestDecodeYAMLJSONSymmetry(t *testing.T) {
	jp, yp := twinPaths(t)
	jdata, err := os.ReadFile(jp)
	if err != nil {
		t.Fatal(err)
	}
	ydata, err := os.ReadFile(yp)
	if err != nil {
		t.Fatal(err)
	}
	jsp, err := Decode(jdata)
	if err != nil {
		t.Fatal(err)
	}
	ysp, err := DecodeYAML(ydata)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(jsp, ysp) {
		t.Errorf("YAML twin decodes differently from the JSON twin")
	}
	if errs := Validate(jsp); len(errs) != 0 {
		t.Fatalf("JSON twin does not validate: %v", errs)
	}
	if errs := Validate(ysp); len(errs) != 0 {
		t.Errorf("YAML twin validation differs: %v", errs)
	}
}

func TestDecodeYAMLModuleForms(t *testing.T) {
	// The JSON form quotes the module ("0x70"); YAML accepts the same
	// quoted string AND the bare hex integer, both decoding to 112.
	for _, doc := range []string{
		"module: \"0x70\"\nchapters: []\n",
		"module: 0x70\nchapters: []\n",
	} {
		sp, err := DecodeYAML([]byte(doc))
		if err != nil {
			t.Fatalf("%q: %v", doc, err)
		}
		if !sp.ModuleSet || sp.Module != 0x70 {
			t.Errorf("%q: module = %d (set %v), want 0x70", doc, sp.Module, sp.ModuleSet)
		}
	}
}

func TestDecodeYAMLErrors(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		want string
	}{
		{"unknown chapter key", "chapters:\n  - filename: a\n    titel: oops\n", "unknown field"},
		{"unknown object key", "chapters:\n  - quests:\n      - tasks:\n          - type: checkmark\n            bob: 1\n", "unknown field"},
		{"duplicate key", "chapters: []\nchapters: []\n", "duplicate key"},
		{"non-string key", "chapters: []\n1: oops\n", "must be a string"},
		{"two documents", "chapters: []\n---\nchapters: []\n", "more than one document"},
		{"not a mapping", "- a\n- b\n", "cannot unmarshal array"}, // a list decodes to a JSON array; Decode rejects it
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeYAML([]byte(tc.doc))
			if err == nil {
				t.Fatalf("must error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

// TestDecodeYAMLRewardCurveTwin: the 4vq.6 symmetry spec has a YAML twin
// too, decoding equal to its JSON form — the generator's policy file can
// be reviewed in either format.
func TestDecodeYAMLRewardCurveTwin(t *testing.T) {
	jdata, err := os.ReadFile(filepath.Join("..", "..", "testdata", "specs", "reward_curve.json"))
	if err != nil {
		t.Fatal(err)
	}
	ydata, err := os.ReadFile(filepath.Join("..", "..", "testdata", "specs", "reward_curve.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	jsp, err := Decode(jdata)
	if err != nil {
		t.Fatal(err)
	}
	ysp, err := DecodeYAML(ydata)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(jsp, ysp) {
		t.Errorf("reward_curve YAML twin decodes differently from its JSON twin")
	}
}
