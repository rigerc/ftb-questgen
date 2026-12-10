package pack

// Item-manifest tests (PLAN.md §1.7, §8): build-once manifests from the
// fixture jars, manifest-first checking with the jar-scan fallback, and
// the unknown-id set the WARN-grade checks consume.

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBuildItemManifest(t *testing.T) {
	mods := fixturePack(t)
	out := filepath.Join(t.TempDir(), "items.json")
	man, warnings, err := BuildItemManifest(mods, out)
	if err != nil {
		t.Fatalf("BuildItemManifest: %v", err)
	}
	if len(warnings) == 0 {
		t.Error("build lost the scan warnings (corrupt jar, lang-less jar)")
	}

	// Structure: namespaces sorted, from_jar provenance, items sorted.
	if len(man.Namespaces) == 0 {
		t.Fatal("manifest has no namespaces")
	}
	var names []string
	for _, ns := range man.Namespaces {
		names = append(names, ns.Name)
		if !sortedStrings(ns.Items) {
			t.Errorf("namespace %s items not sorted", ns.Name)
		}
	}
	if !sortedStrings(names) {
		t.Errorf("namespaces not sorted: %v", names)
	}
	var api *ManifestNamespace
	for i := range man.Namespaces {
		if man.Namespaces[i].Name == "testapi" {
			api = &man.Namespaces[i]
		}
	}
	if api == nil {
		t.Fatal("testapi namespace missing (nested jar items must land)")
	}
	if api.FromJar != "testother-1.0.0.jar!META-INF/jarlibs/mod/testapi-1.0.0.jar" {
		t.Errorf("testapi from_jar = %q, want the nested jar's provenance", api.FromJar)
	}
	if !reflect.DeepEqual(api.Items, []string{"testapi:core"}) {
		t.Errorf("testapi items = %v", api.Items)
	}

	// The file on disk is the same manifest, readable.
	reread, err := ReadItemManifest(out)
	if err != nil {
		t.Fatalf("ReadItemManifest: %v", err)
	}
	if !reflect.DeepEqual(reread.Namespaces, man.Namespaces) {
		t.Errorf("reread namespaces differ from built")
	}
	known := reread.KnownIDs()
	for _, id := range []string{"testcore:iron_plate", "minecraft:iron_ingot", "testapi:core"} {
		if !known[id] {
			t.Errorf("manifest does not know %q", id)
		}
	}
	if known["ftbquests:missing_item"] {
		t.Error("manifest must not invent ids")
	}
}

// TestKnownItemIDsManifestFirst: an explicit manifest is used as-is; an
// unreadable one is an error, never a silent jar fallback (the caller
// named that file).
func TestKnownItemIDsManifestFirst(t *testing.T) {
	mods := fixturePack(t)
	out := filepath.Join(t.TempDir(), "items.json")
	if _, _, err := BuildItemManifest(mods, out); err != nil {
		t.Fatal(err)
	}
	src, err := KnownItemIDs(mods, out)
	if err != nil {
		t.Fatal(err)
	}
	if src.Source != "manifest:"+out {
		t.Errorf("source = %q, want the manifest", src.Source)
	}
	if !src.IDs["testcore:iron_plate"] {
		t.Error("manifest source does not know testcore:iron_plate")
	}

	if _, err := KnownItemIDs(mods, filepath.Join(t.TempDir(), "absent.json")); err == nil {
		t.Error("unreadable explicit manifest must error, not fall back")
	}
}

// TestUnknownItems: the unknown set is sorted, de-duplicated, and only
// carries ids the source lacks — the input the WARN-grade checks print.
func TestUnknownItems(t *testing.T) {
	known := map[string]bool{"minecraft:iron_ingot": true, "testcore:iron_plate": true}
	got := UnknownItems(known, []string{
		"minecraft:iron_ingot",
		"typo:ironplate", "typo:ironplate", "typo:aaaa", "testcore:iron_plate",
	})
	want := []string{"typo:aaaa", "typo:ironplate"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("UnknownItems = %v, want %v (sorted, deduped)", got, want)
	}
}

func sortedStrings(xs []string) bool { return sortStringsAreSorted(xs) }

func sortStringsAreSorted(xs []string) bool {
	for i := 1; i < len(xs); i++ {
		if xs[i-1] > xs[i] {
			return false
		}
	}
	return true
}

// TestReadItemManifestGarbage: a non-manifest file is a readable error,
// never an empty known set (no silent success).
func TestReadItemManifestGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "items.json")
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadItemManifest(path); err == nil {
		t.Error("garbage manifest must error")
	}
}
