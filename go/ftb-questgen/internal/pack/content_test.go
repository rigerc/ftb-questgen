package pack

// M7 content-scan acceptance (PLAN.md §7 M7 row): the scanner reads lang
// keys (with the dotted-namespace trap handled), recipes (item, tag and
// condition ingredients), tag definitions and one NESTED jar, on the
// deterministic and degrading contract of content.go.

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestScanContentFixturePack(t *testing.T) {
	mods := fixturePack(t)
	c, err := ScanContent(mods)
	if err != nil {
		t.Fatalf("ScanContent: %v", err)
	}

	// --- jars, including the nested one ---------------------------------
	var names []string
	for _, j := range c.Jars {
		names = append(names, j.Name)
	}
	wantJars := []string{
		// The corrupt jar warns and yields no record; the nested jar
		// records with its outer's provenance.
		"testcore-1.0.0.jar",
		"testmach-1.0.0.jar",
		"testother-1.0.0.jar",
		"testother-1.0.0.jar!META-INF/jarlibs/mod/testapi-1.0.0.jar",
	}
	if !reflect.DeepEqual(names, wantJars) {
		t.Errorf("jars = %v, want %v (sorted, nested recorded)", names, wantJars)
	}
	var nested *JarRecord
	for i := range c.Jars {
		if c.Jars[i].NestedIn != "" {
			nested = &c.Jars[i]
		}
	}
	if nested == nil {
		t.Fatal("no nested jar record")
	}
	if nested.NestedIn != "testother-1.0.0.jar" || nested.Path != "" {
		t.Errorf("nested record = %+v, want NestedIn=testother-1.0.0.jar, no Path", *nested)
	}
	if nested.LangFiles != 1 || nested.RecipeFiles != 1 {
		t.Errorf("nested jar contributed lang=%d recipe=%d, want 1/1", nested.LangFiles, nested.RecipeFiles)
	}

	// --- lang keys and the dotted-namespace trap ------------------------
	assertSorted(t, "items", c.Items)
	for _, id := range []string{
		"testcore:raw_iron_chunk", "testcore:iron_dust",
		"testcore:wrought_iron_ingot", "testcore:iron_plate",
		"testcore:screw", "testcore:plate_press", "testcore:machine_frame",
		// recipe-side ids without lang keys
		"testmach:press", "testmach:circuit", "testother:gadget",
		"testapi:core", // from the NESTED jar
		// vanilla ids named by recipe item fields are manifest-known
		"minecraft:redstone", "minecraft:glass", "minecraft:iron_ingot",
		"minecraft:stick",
	} {
		if !contains(c.Items, id) {
			t.Errorf("item %q missing from Items", id)
		}
	}
	for _, trap := range []string{
		"testcore:plate_press.desc", // tooltip key path is not [a-z0-9_]+
		"fakeequip:tools.black",     // dotted-namespace trap: tooltip key
		"testcore:tools.black",
	} {
		if contains(c.Items, trap) {
			t.Errorf("trap key leaked into Items as %q", trap)
		}
	}

	// --- display names --------------------------------------------------
	wantNames := map[string]string{
		"testcore:raw_iron_chunk":     "Raw Iron Chunk",
		"testcore:iron_dust":          "Iron Dust",
		"testcore:wrought_iron_ingot": "Wrought Iron Ingot",
		"testcore:iron_plate":         "Iron Plate",
		"testcore:screw":              "Screw",
		"testcore:plate_press":        "Plate Press",
		"testcore:machine_frame":      "Machine Frame", // block.* key
		"testmach:press":              "Press",
		"testapi:core":                "API Core", // nested jar lang
	}
	for id, want := range wantNames {
		if got := c.Names[id]; got != want {
			t.Errorf("Names[%q] = %q, want %q", id, got, want)
		}
	}

	// --- recipes ---------------------------------------------------------
	// Registry-name byte order: the result item id leads.
	var last string
	for _, r := range c.Recipes {
		if r.Result < last && last != "" {
			t.Errorf("recipes not in result byte order at %q after %q", r.Result, last)
		}
		last = r.Result
	}
	byResult := map[string][]Recipe{}
	for _, r := range c.Recipes {
		byResult[r.Result] = append(byResult[r.Result], r)
	}
	ironDust := byResult["testcore:iron_dust"]
	if len(ironDust) != 1 || ironDust[0].ResultCount != 2 ||
		!reflect.DeepEqual(ironDust[0].Ingredients, []string{"testcore:raw_iron_chunk"}) {
		t.Errorf("iron_dust recipes = %+v", ironDust)
	}
	wrought := byResult["testcore:wrought_iron_ingot"]
	if len(wrought) != 1 || wrought[0].Type != "minecraft:smelting" {
		t.Errorf("wrought recipes = %+v, want one smelting recipe", wrought)
	}
	plate := byResult["testcore:iron_plate"]
	if len(plate) != 1 {
		t.Fatalf("iron_plate recipes = %+v, want exactly one", plate)
	}
	if !reflect.DeepEqual(plate[0].Ingredients, []string{"#c:ingots/iron"}) {
		t.Errorf("iron_plate ingredients = %v, want the tag token", plate[0].Ingredients)
	}
	press := byResult["testmach:press"]
	if len(press) != 1 {
		t.Fatalf("press recipes = %+v", press)
	}
	wantPress := []string{
		"minecraft:redstone", "testcore:iron_plate", "testcore:screw",
	}
	if !reflect.DeepEqual(press[0].Ingredients, wantPress) {
		t.Errorf("press ingredients = %v, want %v", press[0].Ingredients, wantPress)
	}

	// --- gated recipe kept with its gate ---------------------------------
	core := byResult["testcore:quantum_core"]
	if len(core) != 1 || !reflect.DeepEqual(core[0].GatedBy, []string{"missingmod"}) {
		t.Errorf("quantum_core recipes = %+v, want one recipe gated on missingmod", core)
	}

	// --- tags -------------------------------------------------------------
	if got := c.Tags["c:ingots/iron"]; !reflect.DeepEqual(got,
		[]string{"minecraft:iron_ingot", "testcore:wrought_iron_ingot"}) {
		t.Errorf("tag c:ingots/iron = %v", got)
	}
	if got := c.Tags["testcore:plates"]; !reflect.DeepEqual(got, []string{"testcore:iron_plate"}) {
		t.Errorf("tag testcore:plates = %v", got)
	}

	// --- namespaces and provenance ---------------------------------------
	assertSorted(t, "namespaces", c.Namespaces)
	for _, ns := range []string{"c", "testapi", "testcore", "testmach", "testother"} {
		if !contains(c.Namespaces, ns) {
			t.Errorf("namespace %q missing", ns)
		}
	}
	if src := c.NamespaceSources["testapi"]; src != "testother-1.0.0.jar!META-INF/jarlibs/mod/testapi-1.0.0.jar" {
		t.Errorf("NamespaceSources[testapi] = %q, want the nested jar's provenance", src)
	}

	// --- degradation: the corrupt jar and the lang-less jar warn ---------
	var corruptWarn, langWarn bool
	for _, w := range c.Warnings {
		if strings.Contains(w, "broken-1.0.0.jar") && strings.Contains(w, "not a readable zip archive") {
			corruptWarn = true
		}
		if strings.Contains(w, "testother-1.0.0.jar") && strings.Contains(w, "no en_us.json") {
			langWarn = true
		}
	}
	if !corruptWarn {
		t.Errorf("warnings = %v, want one for the corrupt jar", c.Warnings)
	}
	if !langWarn {
		t.Errorf("warnings = %v, want one for the lang-less jar", c.Warnings)
	}
	assertSorted(t, "warnings", c.Warnings)
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// TestScanContentJarCollision: the portable-output hard error — a
// case-insensitive jar filename collision in the mods dir must fail the
// scan, not silently trust whichever file a case-sensitive filesystem
// kept (the same rule Scan enforces on the filename listing).
func TestScanContentJarCollision(t *testing.T) {
	mods := writeFixturePack(t, t.TempDir(), []jarSpec{
		{name: "testcore-1.0.0.jar", entries: map[string]string{}},
	})
	// A case-colliding twin that only a case-sensitive filesystem keeps.
	dup := filepath.Join(mods, "Testcore-1.0.0.jar")
	if err := os.WriteFile(dup, []byte("PK\x03\x04 stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := ScanContent(mods)
	if err == nil || !strings.Contains(err.Error(), "case-insensitive filename collision") {
		t.Errorf("ScanContent error = %v, want a case-collision error", err)
	}
}
