package snbt

import (
	"strings"
	"testing"
)

// TestCanonicalDumpShape pins the canonical writer's form (PLAN §6.2): keys
// alphabetical, tab indent, inline primitive lists, empty-container forms,
// trailing newline.
func TestCanonicalDumpShape(t *testing.T) {
	root := &Compound{}
	addStr(root, "filename", "basics")
	addStr(root, "id", "2A2A2A2A2A2A2A2A")
	addBool(root, "default_hide_dependency_lines", false)
	addStr(root, "title", "Basics")
	addList(root, "subtitle", "&7Inline subtitle", "second line")

	q := &Compound{}
	addStr(q, "id", "2B2B2B2B2B2B2B2B")
	addStr(q, "title", "First steps")
	addList(q, "dependencies", "1111111111111111", "2222222222222222")
	addCompoundList(root, "quests", q)

	want := `{
	default_hide_dependency_lines: false
	filename: "basics"
	id: "2A2A2A2A2A2A2A2A"
	quests: [
		{
			dependencies: ["1111111111111111" "2222222222222222"]
			id: "2B2B2B2B2B2B2B2B"
			title: "First steps"
		}
	]
	subtitle: ["&7Inline subtitle" "second line"]
	title: "Basics"
}
`
	if got := string(Dump(root)); got != want {
		t.Fatalf("Dump mismatch:\n got:\n%s\nwant:\n%s", got, want)
	}
}

// TestCanonicalDumpRoundTrips: what Dump writes, the parser reads back.
func TestCanonicalDumpRoundTrips(t *testing.T) {
	root := &Compound{}
	addStr(root, "id", "7B70000600000001")
	addInt(root, "loot_size", 1)
	addLong(root, "table_id", 8894609289826533377)
	addFloat(root, "weight", 15)

	f, err := Parse(Dump(root))
	if err != nil {
		t.Fatalf("parse Dump output: %v", err)
	}
	doc := f.Root.(*Compound)
	if got := scalar(doc, "id"); got != "7B70000600000001" {
		t.Errorf("id = %q", got)
	}
	long, err := scalarLong(doc, "table_id")
	if err != nil || long != 8894609289826533377 {
		t.Errorf("table_id = %d, %v", long, err)
	}
	fl, err := scalarFloat(doc, "weight")
	if err != nil || fl != 15 {
		t.Errorf("weight = %g, %v", fl, err)
	}
}

// TestDumpQuotedKeys: odd keys get quoted, bare keys stay bare.
func TestDumpQuotedKeys(t *testing.T) {
	root := &Compound{}
	addStr(root, "plain_key", "a")
	addStr(root, "weird key", "b")
	out := string(Dump(root))
	if !contains1(out, "\tplain_key: \"a\"") {
		t.Errorf("bare key not written bare:\n%s", out)
	}
	if !contains1(out, "\t\"weird key\": \"b\"") {
		t.Errorf("odd key not quoted:\n%s", out)
	}
}

// TestDumpInlineListLimit: primitive lists over the limit go multi-line.
func TestDumpInlineListLimit(t *testing.T) {
	root := &Compound{}
	long := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		long = append(long, "AAAAAAAAAAAAAAAA")
	}
	addList(root, "dependencies", long...)
	out := string(Dump(root))
	if contains1(out, "[AAAAAAAA") {
		t.Errorf("long primitive list should go multi-line:\n%s", out)
	}
	f, err := Parse(Dump(root))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(f.Root.(*Compound).Fields) != 1 {
		t.Fatal("shape lost")
	}
}

// TestDumpEmptyContainers pins the `{ }` / `[ ]` forms.
func TestDumpEmptyContainers(t *testing.T) {
	root := &Compound{}
	addCompoundList(root, "images") // empty list
	addStr(root, "id", "x")
	out := string(Dump(root))
	if !contains1(out, "\timages: [ ]") {
		t.Errorf("empty list form:\n%s", out)
	}
	empty := &Compound{}
	addCompoundField(root, "icon", empty)
	out = string(Dump(root))
	if !contains1(out, "\ticon: { }") {
		t.Errorf("empty compound form:\n%s", out)
	}
}

// --- helpers ------------------------------------------------------------

func addStr(doc *Compound, key, val string) {
	sc := NewString(val)
	doc.Fields = append(doc.Fields, Field{Key: key, KeyRaw: key, Infix: " ", Value: &sc})
}

func addBool(doc *Compound, key string, b bool) {
	sc := NewBool(b)
	doc.Fields = append(doc.Fields, Field{Key: key, KeyRaw: key, Infix: " ", Value: &sc})
}

func addInt(doc *Compound, key string, v int) {
	sc := NewInt(v)
	doc.Fields = append(doc.Fields, Field{Key: key, KeyRaw: key, Infix: " ", Value: &sc})
}

func addLong(doc *Compound, key string, v int64) {
	sc := NewLong(v)
	doc.Fields = append(doc.Fields, Field{Key: key, KeyRaw: key, Infix: " ", Value: &sc})
}

func addFloat(doc *Compound, key string, v float64) {
	sc := NewFloat(v)
	doc.Fields = append(doc.Fields, Field{Key: key, KeyRaw: key, Infix: " ", Value: &sc})
}

func addList(doc *Compound, key string, items ...string) {
	list := &List{}
	for _, it := range items {
		sc := NewString(it)
		list.Items = append(list.Items, Item{Value: &sc})
	}
	doc.Fields = append(doc.Fields, Field{Key: key, KeyRaw: key, Infix: " ", Value: list})
}

func addCompoundList(doc *Compound, key string, comps ...*Compound) {
	list := &List{}
	for _, c := range comps {
		list.Items = append(list.Items, Item{Value: c})
	}
	doc.Fields = append(doc.Fields, Field{Key: key, KeyRaw: key, Infix: " ", Value: list})
}

func addCompoundField(doc *Compound, key string, c *Compound) {
	doc.Fields = append(doc.Fields, Field{Key: key, KeyRaw: key, Infix: " ", Value: c})
}

func scalar(doc *Compound, key string) string {
	v, ok := doc.Get(key)
	if !ok {
		return ""
	}
	s, ok := v.(*Scalar)
	if !ok {
		return ""
	}
	return s.Text()
}

func scalarLong(doc *Compound, key string) (int64, error) {
	v, ok := doc.Get(key)
	if !ok {
		return 0, nil
	}
	return v.(*Scalar).Int64()
}

func scalarFloat(doc *Compound, key string) (float64, error) {
	v, ok := doc.Get(key)
	if !ok {
		return 0, nil
	}
	return v.(*Scalar).Float64()
}

func contains1(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}
