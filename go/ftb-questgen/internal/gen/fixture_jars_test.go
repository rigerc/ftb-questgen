package gen

// Test fixture jars for the generator tests. Generated at test time with
// archive/zip (never committed as binaries). The content mirrors the
// pack package's fixture pack (internal/pack/fixture_jars_test.go) so the
// golden spec runs through the real scan path — jars → ScanContent →
// Generate — and both halves see the same pack. The duplication is
// deliberate: test helpers do not ship across packages.

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

type testJar struct {
	name    string
	entries map[string]string
}

func writeTestPack(t *testing.T, dir string, jars []testJar) string {
	t.Helper()
	mods := filepath.Join(dir, "mods")
	if err := os.MkdirAll(mods, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, j := range jars {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		names := make([]string, 0, len(j.entries))
		for name := range j.entries {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			f, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write([]byte(j.entries[name])); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mods, j.name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return mods
}

// jsonLines is a tiny helper keeping fixture JSON readable.
func jsonLines(lines ...string) string { return catLines(lines...) }

func catLines(lines ...string) string {
	out := ""
	for i, l := range lines {
		out += l
		if i < len(lines)-1 {
			out += "\n"
		}
	}
	return out
}

// fixturePack builds the same pack the pack-package tests use: two
// content mods, a tag with alternatives, smelting, one nested jar, and
// vanilla items referenced by recipes.
func fixturePack(t *testing.T) string {
	t.Helper()
	return writeTestPack(t, t.TempDir(), []testJar{
		{
			name: "testcore-1.0.0.jar",
			entries: map[string]string{
				"assets/testcore/lang/en_us.json": jsonLines(
					`{`,
					`  "item.testcore.raw_iron_chunk": "Raw Iron Chunk",`,
					`  "item.testcore.iron_dust": "Iron Dust",`,
					`  "item.testcore.wrought_iron_ingot": "Wrought Iron Ingot",`,
					`  "item.testcore.iron_plate": "Iron Plate",`,
					`  "item.testcore.screw": "Screw",`,
					`  "item.testcore.plate_press": "Plate Press",`,
					`  "block.testcore.machine_frame": "Machine Frame"`,
					`}`),
				"data/testcore/recipes/iron_dust.json": jsonLines(
					`{`,
					`  "type": "minecraft:crafting_shapeless",`,
					`  "ingredients": [ { "item": "testcore:raw_iron_chunk" } ],`,
					`  "result": { "id": "testcore:iron_dust", "count": 2 }`,
					`}`),
				"data/testcore/recipes/wrought_iron_ingot.json": jsonLines(
					`{`,
					`  "type": "minecraft:smelting",`,
					`  "ingredient": { "item": "testcore:raw_iron_chunk" },`,
					`  "result": { "id": "testcore:wrought_iron_ingot", "count": 1 }`,
					`}`),
				"data/testcore/recipes/iron_plate.json": jsonLines(
					`{`,
					`  "type": "minecraft:crafting_shaped",`,
					`  "pattern": [ "II", "II" ],`,
					`  "key": { "I": { "tag": "c:ingots/iron" } },`,
					`  "result": { "id": "testcore:iron_plate", "count": 1 }`,
					`}`),
				"data/testcore/recipes/screw.json": jsonLines(
					`{`,
					`  "type": "minecraft:crafting_shaped",`,
					`  "pattern": [ "P" ],`,
					`  "key": { "P": { "tag": "testcore:plates" } },`,
					`  "result": { "id": "testcore:screw", "count": 3 }`,
					`}`),
				"data/testcore/recipes/plate_press.json": jsonLines(
					`{`,
					`  "type": "minecraft:crafting_shaped",`,
					`  "pattern": [ "IRG" ],`,
					`  "key": {`,
					`    "I": { "item": "testcore:iron_plate" },`,
					`    "R": { "item": "minecraft:redstone" },`,
					`    "G": { "item": "minecraft:glass" }`,
					`  },`,
					`  "result": { "id": "testcore:plate_press", "count": 1 }`,
					`}`),
				"data/testcore/recipes/machine_frame.json": jsonLines(
					`{`,
					`  "type": "minecraft:crafting_shaped",`,
					`  "pattern": [ "IR", "RI" ],`,
					`  "key": {`,
					`    "I": { "item": "testcore:iron_plate" },`,
					`    "R": { "item": "minecraft:redstone" }`,
					`  },`,
					`  "result": { "id": "testcore:machine_frame", "count": 1 }`,
					`}`),
				"data/testcore/tags/item/plates.json": `{ "values": [ "testcore:iron_plate" ] }`,
			},
		},
		{
			name: "testmach-1.0.0.jar",
			entries: map[string]string{
				"assets/testmach/lang/en_us.json": jsonLines(
					`{`,
					`  "item.testmach.press": "Press",`,
					`  "item.testmach.circuit": "Logic Circuit"`,
					`}`),
				"data/testmach/recipes/press.json": jsonLines(
					`{`,
					`  "type": "minecraft:crafting_shaped",`,
					`  "pattern": [ "ISR" ],`,
					`  "key": {`,
					`    "I": { "item": "testcore:iron_plate" },`,
					`    "S": { "item": "testcore:screw" },`,
					`    "R": { "item": "minecraft:redstone" }`,
					`  },`,
					`  "result": { "id": "testmach:press", "count": 1 }`,
					`}`),
				"data/testmach/recipes/circuit.json": jsonLines(
					`{`,
					`  "type": "minecraft:crafting_shaped",`,
					`  "pattern": [ "RI" ],`,
					`  "key": {`,
					`    "R": { "item": "minecraft:redstone" },`,
					`    "I": { "item": "minecraft:iron_ingot" }`,
					`  },`,
					`  "result": { "id": "testmach:circuit", "count": 1 }`,
					`}`),
				"data/c/tags/item/ingots/iron.json": jsonLines(
					`{ "values": [`,
					`  "minecraft:iron_ingot",`,
					`  "testcore:wrought_iron_ingot"`,
					`] }`),
			},
		},
	})
}

// cyclePack builds a three-item cycle: a from b, b from c, c from a.
// Three items, not two: two-item cycles are storage pairs and are pruned
// before the cycle check (the oracle's rule).
func cyclePack(t *testing.T) string {
	t.Helper()
	return writeTestPack(t, t.TempDir(), []testJar{{
		name: "cycmod-1.0.0.jar",
		entries: map[string]string{
			"assets/cycmod/lang/en_us.json": `{ "item.cycmod.a": "A", "item.cycmod.b": "B", "item.cycmod.c": "C" }`,
			"data/cycmod/recipes/a.json": jsonLines(
				`{"type":"minecraft:crafting_shapeless",`,
				` "ingredients":[{"item":"cycmod:b"}],`,
				` "result":{"id":"cycmod:a","count":1}}`),
			"data/cycmod/recipes/b.json": jsonLines(
				`{"type":"minecraft:crafting_shapeless",`,
				` "ingredients":[{"item":"cycmod:c"}],`,
				` "result":{"id":"cycmod:b","count":1}}`),
			"data/cycmod/recipes/c.json": jsonLines(
				`{"type":"minecraft:crafting_shapeless",`,
				` "ingredients":[{"item":"cycmod:a"}],`,
				` "result":{"id":"cycmod:c","count":1}}`),
		},
	}})
}
