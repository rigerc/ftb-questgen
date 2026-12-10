package gates

// Questlog gate tests (QL1–QL10, QUESTLOG-PLAN §5/§6 Q5). All offline: the
// fixtures are JSON trees under testdata/questlog-lint/, and the schema
// compile test swaps the process-wide HTTP transport for one that fails, so
// any attempt to fetch a metaschema or a remote `$ref` would break the test
// rather than reach the network (AGENTS.md "No network").

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	qlschemas "ftb-questgen/schemas/questlog"
)

const (
	tdQuestlogValid  = "../../testdata/questlog/valid"
	tdQuestlogNested = "../../testdata/questlog/nested"
	tdQuestlogLint   = "../../testdata/questlog-lint"
	tdQuestlogItems  = tdQuestlogLint + "/items.json"
)

func qlSig(f Finding) string {
	return fmt.Sprintf("%s|%s|%s|%s", f.Rule, f.Severity, f.File, f.Message)
}

func qlSigs(fs []Finding) []string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		out = append(out, qlSig(f))
	}
	return out
}

func lintQuestlog(t *testing.T, dir string, opts QuestlogOptions) []Finding {
	t.Helper()
	findings, err := LintQuestlogDir(dir, opts)
	if err != nil {
		t.Fatalf("LintQuestlogDir(%s): %v", dir, err)
	}
	return findings
}

func assertQLFindings(t *testing.T, want []string, got []Finding) {
	t.Helper()
	gotSigs := qlSigs(got)
	if strings.Join(want, "\n") == strings.Join(gotSigs, "\n") {
		return
	}
	t.Fatalf("findings differ\n want:\n  %s\ngot:\n  %s",
		strings.Join(want, "\n  "), strings.Join(gotSigs, "\n  "))
}

// TestQuestlogValidTreesLintClean pins the positive fixtures: the QL4 skip is
// the only finding without a manifest, and it is a WARN (never blocking).
func TestQuestlogValidTreesLintClean(t *testing.T) {
	skip := "QL4|WARN||item id check skipped: no item manifest (--items) — QL4 did not run"
	for _, dir := range []string{tdQuestlogValid, tdQuestlogNested} {
		t.Run(dir, func(t *testing.T) {
			findings := lintQuestlog(t, dir, QuestlogOptions{})
			assertQLFindings(t, []string{skip}, findings)
			if blocked := BlockingFindings(findings, false); len(blocked) != 0 {
				t.Errorf("blocking findings on a valid tree: %v", qlSigs(blocked))
			}
		})
	}
}

// TestQuestlogGateFixtures is the fixture → finding table: one broken tree per
// gate, each reproducing its finding exactly (rule, severity, file, message,
// including the JSON pointer). QL7's fixture also trips QL2's minimum, and the
// QL6 fixture necessarily also reports the QL5 cycle that causes it — those
// overlaps are the gates honestly reporting one authoring defect twice.
func TestQuestlogGateFixtures(t *testing.T) {
	cases := []struct {
		name  string
		dir   string
		items string
		want  []string
	}{
		{
			name:  "QL1 path charset",
			dir:   "ql1-path",
			items: tdQuestlogItems,
			want: []string{
				`QL1|hard|quests/Core/bad.json|quest file path "quests/Core/bad.json" is not a clean [a-z0-9_./-] relative path (found "C")`,
			},
		},
		{
			name:  "QL2 unknown field",
			dir:   "ql2-unknown-field",
			items: tdQuestlogItems,
			want: []string{
				`QL2|hard|quests/core/bad_field.json|field is not allowed here (at /bogus)`,
			},
		},
		{
			name:  "QL3 dangling quest reference",
			dir:   "ql3-dangling",
			items: tdQuestlogItems,
			want: []string{
				`QL3|hard|quests/core/dangling.json|quest_complete target "questlog:core/missing" does not resolve to an emitted quest file (at /requirements/0/quest)`,
			},
		},
		{
			name:  "QL3 rich-text image links",
			dir:   "ql3-links",
			items: tdQuestlogItems,
			want: []string{
				`QL3|WARN|quests/core/bad_animated.json|image link "image:minecraft:textures/gui/anim.png:16:16:0:100" frames must be a positive integer (got "0") (at /description)`,
				`QL3|WARN|quests/core/bad_animated.json|image link "image:minecraft:textures/gui/anim.png:16:16:4:12.5" frame_time must be a positive integer (got "12.5") (at /description)`,
				`QL3|WARN|quests/core/bad_bounds.json|image link "image:minecraft:textures/gui/icon.png:0:16" width must be a positive integer (got "0") (at /description)`,
				`QL3|WARN|quests/core/bad_bounds.json|image link "image:minecraft:textures/gui/icon.png:16:tall" height must be a positive integer (got "tall") (at /description)`,
				`QL3|WARN|quests/core/bad_charset.json|image link "image:minecraft:Textures/Gui/Icon.png" is not a valid resource location (want lowercase namespace:path) (at /description)`,
			},
		},
		{
			name:  "QL4 item absent from manifest",
			dir:   "ql4-item",
			items: tdQuestlogItems,
			want: []string{
				`QL4|WARN|quests/core/missing_item.json|item id "minecraft:not_in_manifest" is not in the pack manifest (at /objectives/0/item)`,
			},
		},
		{
			name:  "QL5 requirement cycle",
			dir:   "ql5-cycle",
			items: tdQuestlogItems,
			want: []string{
				`QL5|hard||quest_complete cycle: questlog:core/a -> questlog:core/b -> questlog:core/a`,
			},
		},
		{
			name:  "QL6 unreachable downstream of a cycle",
			dir:   "ql6-unreachable",
			items: tdQuestlogItems,
			want: []string{
				`QL5|hard||quest_complete cycle: questlog:core/a -> questlog:core/b -> questlog:core/a`,
				`QL6|hard|quests/core/c.json|quest is unreachable from any cycle-free root — no prerequisite chain can complete`,
			},
		},
		{
			name:  "QL7 explicit required_amount below 1",
			dir:   "ql7-required-amount",
			items: tdQuestlogItems,
			want: []string{
				`QL2|hard|quests/core/zero.json|must be >= 1 (got 0) (at /objectives/0/required_amount)`,
				`QL7|hard|quests/core/zero.json|required_amount must be an integer >= 1 (got 0) (at /objectives/0/required_amount)`,
			},
		},
		{
			name:  "QL8 duplicate sort_order and title",
			dir:   "ql8-duplicates",
			items: tdQuestlogItems,
			want: []string{
				`QL8|WARN|quests/core/two.json|sort_order 7 collides with "quests/core/one.json" in chapter "questlog:core"`,
				`QL8|WARN|quests/core/two.json|title "Twin" is already used by "quests/core/one.json" in chapter "questlog:core"`,
			},
		},
		{
			name:  "QL8 deprecated order alias without sort_order",
			dir:   "ql8-order",
			items: tdQuestlogItems,
			want: []string{
				`QL8|WARN|quests/core/legacy.json|deprecated order alias with no sort_order (the loader still honours it; emit sort_order)`,
			},
		},
		{
			name:  "QL9 TODO residue",
			dir:   "ql9-todo",
			items: tdQuestlogItems,
			want: []string{
				`QL9|WARN|quests/core/todo.json|TODO prose placeholder TODO:write (rewrite before this reaches players) (at /description/0)`,
				`QL9|WARN|quests/core/todo.json|TODO prose placeholder TODO:polish (rewrite before this reaches players) (at /title)`,
			},
		},
		{
			name:  "QL10 @e selector",
			dir:   "ql10-at-e",
			items: tdQuestlogItems,
			want: []string{
				`QL10|hard|quests/core/atelier.json|command uses an @e selector — Questlog runs it as the player, so @e hits every entity nearby; pass --allow-at-e to permit (at /rewards/0/command)`,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := lintQuestlog(t, tdQuestlogLint+"/"+tc.dir, QuestlogOptions{Items: tc.items})
			assertQLFindings(t, tc.want, findings)
		})
	}
}

// TestQuestlogAllowAtE turns QL10's opt-out on for the same fixture.
func TestQuestlogAllowAtE(t *testing.T) {
	findings := lintQuestlog(t, tdQuestlogLint+"/ql10-at-e", QuestlogOptions{
		Items:    tdQuestlogItems,
		AllowAtE: true,
	})
	assertQLFindings(t, nil, findings)
}

// TestQuestlogLooseMode documents the escape hatch: the same unknown field is
// silent under --questlog-loose (schemas/questlog/README.md, "Loose mode").
func TestQuestlogLooseMode(t *testing.T) {
	findings := lintQuestlog(t, tdQuestlogLint+"/ql2-unknown-field", QuestlogOptions{
		Items: tdQuestlogItems,
		Loose: true,
	})
	assertQLFindings(t, nil, findings)
}

// TestQuestlogMissingManifest pins QL4's skipped state: it says it did not
// run rather than passing silently, and it never blocks.
func TestQuestlogMissingManifest(t *testing.T) {
	findings := lintQuestlog(t, tdQuestlogLint+"/ql4-item", QuestlogOptions{})
	assertQLFindings(t, []string{
		"QL4|WARN||item id check skipped: no item manifest (--items) — QL4 did not run",
	}, findings)
}

// ----- offline schema engine ------------------------------------------------

// failTransport refuses every request and counts the attempts, so a library
// or schema that tried to fetch a metaschema/`$ref` would fail loudly instead
// of depending on the machine's network state.
type failTransport struct {
	calls int
}

func (f *failTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls++
	return nil, errors.New("network forbidden in tests")
}

// TestQuestlogSchemaCompileIsOffline swaps http.DefaultTransport while the
// schemas compile and validate. The jsonschema/v6 library bundles the draft
// 2020-12 metaschema (its draft table compiles from built-in documents), and
// the gates' loader serves only the embedded schemas/questlog files — so the
// transport must never be touched, on a valid or an invalid document.
func TestQuestlogSchemaCompileIsOffline(t *testing.T) {
	rt := &failTransport{}
	orig := http.DefaultTransport
	http.DefaultTransport = rt
	defer func() { http.DefaultTransport = orig }()

	schemas, err := compileQuestlogSchemas(false)
	if err != nil {
		t.Fatalf("compile questlog schemas offline: %v", err)
	}
	for kind, sch := range schemas {
		if sch.DraftVersion != 2020 {
			t.Errorf("%s.json draft = %d, want 2020 (draft 2020-12)", kind, sch.DraftVersion)
		}
		if !strings.Contains(sch.Location, "schemas/questlog/") {
			t.Errorf("%s.json location = %q, want the embedded questlog base", kind, sch.Location)
		}
	}

	// A valid document and an invalid one, so both the happy path and the
	// error-building path (which formats messages) run with the network shut.
	good := map[string]any{"title": "Offline"}
	if err := schemas["quest"].Validate(good); err != nil {
		t.Errorf("valid quest rejected offline: %v", err)
	}
	bad := map[string]any{"title": "Offline", "bogus": true}
	if err := schemas["quest"].Validate(bad); err == nil {
		t.Error("quest with an unknown field passed validation")
	}
	if rt.calls != 0 {
		t.Fatalf("schema compile/validate made %d HTTP request(s), want 0", rt.calls)
	}
}

// TestQuestlogLoaderRefusesRemoteURLs pins the loader's boundary directly:
// only the embedded document names resolve; a network `$ref` is an error, not
// a fetch.
func TestQuestlogLoaderRefusesRemoteURLs(t *testing.T) {
	l := questlogLoader{}
	for _, u := range []string{
		"https://json-schema.org/draft/2020-12/schema",
		"http://example.com/evil.json",
		"file:///etc/passwd",
	} {
		if _, err := l.Load(u); err == nil {
			t.Errorf("loader accepted %q; want a refusal", u)
		}
	}
	if _, err := l.Load(qlschemas.Base + "quest.json"); err != nil {
		t.Errorf("loader refused its own document: %v", err)
	}
}
