package modindex

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ftb-questgen/internal/pack"
)

// fixtureFile reads a committed fixture file for direct adapter tests.
func fixtureFile(t *testing.T, parts ...string) (name string, data []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.Join(parts...)))
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	return filepath.Join(parts...), data
}

// TestPackReaderRichEntryFromFixture (ftb-ques-f54): PackReader maps a
// real fixture entry onto pack.Mod with the TOML knowledge intact —
// versions, side, loaders and download data come from the TOML fields,
// never from the filename.
// TestPackReaderRealPrismShape: the real Prism .pw.toml shape (dni
// 2026-12-10, pack-b-questtest mods/.index/accessories.pw.toml et al.) —
// literal-quoted strings, x-prismlauncher-* keys, a plain
// [update.curseforge] table, AND an [[x-prismlauncher-dependencies]]
// array-of-tables after it. The dependencies block is outside the field
// checklist (ignored deliberately, like every unknown key) but must not
// break the parse; the CurseForge ids still come from the TOML.
func TestPackReaderRealPrismShape(t *testing.T) {
	src := `filename = 'accessories-neoforge-1.1.0-beta.54+1.21.1.jar'
name = 'Accessories'
side = 'both'
x-prismlauncher-loaders = [ 'neoforge' ]
x-prismlauncher-lock-update = true
x-prismlauncher-mc-versions = [ '1.21', '1.21.1' ]
x-prismlauncher-release-type = 'Beta'
x-prismlauncher-version-number = '[1.21.1] Accessories [Neoforge] - 1.1.0-beta.54'

[download]
hash = '0d0b07fa319a9f93c82873f9851ad35e100031f6'
hash-format = 'sha1'
mode = 'metadata:curseforge'
url = ''

[update.curseforge]
file-id = 9216447
project-id = 938917

[[x-prismlauncher-dependencies]]
addonId = 532610
type = 'REQUIRED'

[[x-prismlauncher-dependencies]]
addonId = 245211
type = 'OPTIONAL'
`
	r := PackReader()
	mod, err := r.ReadFile("accessories.pw.toml", []byte(src))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if mod.FileName != "accessories-neoforge-1.1.0-beta.54+1.21.1.jar" {
		t.Errorf("FileName = %q", mod.FileName)
	}
	if mod.Side != "both" || mod.ReleaseType != "Beta" {
		t.Errorf("Side = %q, ReleaseType = %q", mod.Side, mod.ReleaseType)
	}
	if len(mod.Loaders) != 1 || mod.Loaders[0] != "neoforge" {
		t.Errorf("Loaders = %v", mod.Loaders)
	}
	if len(mod.MCVersions) != 2 || mod.MCVersions[1] != "1.21.1" {
		t.Errorf("MCVersions = %v", mod.MCVersions)
	}
	if mod.Download.HashFormat != "sha1" || mod.Download.Hash != "0d0b07fa319a9f93c82873f9851ad35e100031f6" {
		t.Errorf("Download = %+v", mod.Download)
	}
	if mod.ProjectID != 938917 || mod.FileID != 9216447 {
		t.Errorf("CurseForge ids = %d/%d, want 938917/9216447 (from the TOML, never the filename)", mod.ProjectID, mod.FileID)
	}
	if mod.Modrinth != nil {
		t.Errorf("Modrinth = %+v, want nil (no [update.modrinth] in the file)", mod.Modrinth)
	}
}

func TestPackReaderRichEntryFromFixture(t *testing.T) {
	r := PackReader()
	if r.DirName() != ".index" {
		t.Errorf("DirName() = %q, want \".index\"", r.DirName())
	}

	name, data := fixtureFile(t, "prism-instance", "mods", ".index", "sodium.toml")
	mod, err := r.ReadFile(filepath.Base(name), data)
	if err != nil {
		t.Fatalf("ReadFile(sodium): %v", err)
	}
	if mod.FileName != "sodium-fabric-0.5.3.jar" || mod.Name != "Sodium" {
		t.Errorf("FileName/Name = %q/%q", mod.FileName, mod.Name)
	}
	if mod.Side != "client" {
		t.Errorf("Side = %q, want client (from TOML, not the jar name)", mod.Side)
	}
	if mod.ReleaseType != "release" || !reflect.DeepEqual(mod.Loaders, []string{"fabric"}) ||
		!reflect.DeepEqual(mod.MCVersions, []string{"1.20.1"}) {
		t.Errorf("prismlauncher fields = release:%q loaders:%v mc:%v", mod.ReleaseType, mod.Loaders, mod.MCVersions)
	}
	if mod.Download.HashFormat != "sha512" || mod.Download.Hash == "" || mod.Download.URL == "" {
		t.Errorf("Download = %+v", mod.Download)
	}
	if mod.Modrinth == nil || mod.Modrinth.ModID != "AANobbMI" || mod.Modrinth.Version != "mc1.20.1-0.5.3" {
		t.Errorf("Modrinth = %+v", mod.Modrinth)
	}

	// [update.curseforge] ids fill the fields the other pack sources use,
	// as ints (never a display string).
	name, data = fixtureFile(t, "prism-instance", "mods", ".index", "jei.toml")
	mod, err = r.ReadFile(filepath.Base(name), data)
	if err != nil {
		t.Fatalf("ReadFile(jei): %v", err)
	}
	if mod.ProjectID != 238222 || mod.FileID != 5555555 {
		t.Errorf("ProjectID/FileID = %d/%d, want 238222/5555555", mod.ProjectID, mod.FileID)
	}
	if mod.Modrinth != nil {
		t.Errorf("Modrinth = %+v, want nil", mod.Modrinth)
	}

	// Optional fields stay zero when the TOML does not carry them
	// (cloth-config carries side and a [download] table, but no
	// x-prismlauncher keys and no update table).
	name, data = fixtureFile(t, "prism-instance", "mods", ".index", "cloth-config.toml")
	mod, err = r.ReadFile(filepath.Base(name), data)
	if err != nil {
		t.Fatalf("ReadFile(cloth-config): %v", err)
	}
	if mod.Side != "both" {
		t.Errorf("Side = %q, want \"both\"", mod.Side)
	}
	if mod.Loaders != nil || mod.MCVersions != nil || mod.ReleaseType != "" || mod.Modrinth != nil ||
		mod.ProjectID != 0 || mod.FileID != 0 {
		t.Errorf("optional fields = %+v, want zero values", mod)
	}
}

// TestPackReaderNotAModEntry (ftb-ques-f54): the adapter's "not a mod
// entry" cases return an empty Mod with no error, which pack.Scan skips
// without a warning: a file that is not .toml, and a file that parses but
// carries no filename key. A genuinely broken entry is still an error.
func TestPackReaderNotAModEntry(t *testing.T) {
	r := packReader{}
	dir := t.TempDir()
	noFilename := filepath.Join(dir, "no-filename.toml")
	if err := writeFile(noFilename, "name = \"Mystery\"\nside = \"both\"\n"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(noFilename)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := r.ReadFile("no-filename.toml", data)
	if err != nil || !reflect.DeepEqual(mod, pack.Mod{}) {
		t.Errorf("no filename = (%+v, %v), want empty skip (parses, names no mod file)", mod, err)
	}

	// Non-metadata names are skipped the same way Load skips them.
	mod, err = r.ReadFile("sodium-fabric-0.5.3.jar", []byte("PK\x03\x04"))
	if err != nil || !reflect.DeepEqual(mod, pack.Mod{}) {
		t.Errorf("non-toml name = (%+v, %v), want empty skip", mod, err)
	}

	// A broken entry is still a per-file error (pack turns it into a
	// warning naming the file).
	_, data = fixtureFile(t, "prism-instance", "mods", ".index", "corrupt.toml")
	if _, err := r.ReadFile("corrupt.toml", data); err == nil {
		t.Error("corrupt.toml parsed with no error; want the per-file error")
	}
}

// TestPackScanPrismFixtureWithRealAdapter (ftb-ques-f54): the full wiring —
// pack.Scan over the committed Prism fixture with the real adapter. The
// corrupt entry becomes a warning naming the file, the remaining entries
// load with their TOML knowledge, and the jar in mods/ is not listed.
func TestPackScanPrismFixtureWithRealAdapter(t *testing.T) {
	rec, err := pack.Scan(filepath.Join(root, "prism-instance"), pack.WithIndexReader(PackReader()))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	var corrupt bool
	for _, w := range rec.Warnings {
		if strings.Contains(w, filepath.Join("mods", ".index", "corrupt.toml")) {
			corrupt = true
		}
	}
	if !corrupt {
		t.Errorf("warnings = %v, want one naming mods/.index/corrupt.toml", rec.Warnings)
	}
	var got []string
	for _, m := range rec.Mods {
		if m.From != "index" {
			t.Errorf("mod %+v: From = %q, want \"index\"", m, m.From)
		}
		got = append(got, m.FileName)
	}
	want := []string{"cloth-config-11.1.106-forge.jar", "jei-1.20.1-forge-15.3.0.4.jar", "sodium-fabric-0.5.3.jar"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mods = %v, want %v (byte-order sorted, jar in mods/ not listed)", got, want)
	}
	for _, m := range rec.Mods {
		if m.FileName == "sodium-fabric-0.5.3.jar" {
			if m.Side != "client" || len(m.Loaders) != 1 || m.Loaders[0] != "fabric" ||
				len(m.MCVersions) != 1 || m.MCVersions[0] != "1.20.1" || m.ReleaseType != "release" {
				t.Errorf("sodium = %+v, want side/loaders/mc-versions/release from TOML", m)
			}
			if m.Modrinth == nil || m.Modrinth.Version != "mc1.20.1-0.5.3" {
				t.Errorf("sodium Modrinth = %+v", m.Modrinth)
			}
		}
	}
}

// TestPackScanDetectedPrismCorruptEntryWarns (ftb-ques-f54): with a
// manifest present, one corrupt .index entry is a warning naming the file
// while the rest of the index still loads — through the real adapter, not
// a test stub.
func TestPackScanDetectedPrismCorruptEntryWarns(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "mmc-pack.json"), []byte(`{"components": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(root, "mods", ".index")
	rich := `name = "Create"
filename = "create-6.0.4.jar"
side = "both"
x-prismlauncher-loaders = ["forge"]
x-prismlauncher-mc-versions = ["1.21.1"]
x-prismlauncher-release-type = "release"

[download]
hash-format = "sha512"
hash = "aa"
url = "https://example.invalid/create.jar"

[update]
[update.modrinth]
mod-id = "LNytGWDc"
version = "6.0.4"
`
	for name, content := range map[string]string{
		"create.toml":  rich,
		"corrupt.toml": "filename = \"broken-metadata.jar\"\n<<< not TOML\n",
	} {
		if err := writeFile(filepath.Join(idx, name), content); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := pack.Scan(root, pack.WithIndexReader(PackReader()))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if rec.Source != pack.SourcePrism {
		t.Errorf("source = %q, want %q", rec.Source, pack.SourcePrism)
	}
	var corrupt bool
	for _, w := range rec.Warnings {
		if strings.Contains(w, "corrupt.toml") {
			corrupt = true
		}
	}
	if !corrupt {
		t.Errorf("warnings = %v, want one naming corrupt.toml", rec.Warnings)
	}
	if len(rec.Mods) != 1 {
		t.Fatalf("mods = %+v, want the one valid entry", rec.Mods)
	}
	m := rec.Mods[0]
	if m.From != "index" || m.FileName != "create-6.0.4.jar" || m.Side != "both" ||
		!reflect.DeepEqual(m.Loaders, []string{"forge"}) || m.ReleaseType != "release" {
		t.Errorf("entry = %+v, want the TOML knowledge carried through", m)
	}
	if m.Modrinth == nil || m.Modrinth.ModID != "LNytGWDc" {
		t.Errorf("Modrinth = %+v", m.Modrinth)
	}
}

// TestPackScanPackwizFixtureWithRealAdapter (ftb-ques-f54): the committed
// packwiz pack root scanned with WithIndexDir(".") — the four mods/*.toml
// entries load (the placeholder jar is skipped by the adapter), and the
// versions come from the TOML fields, not the filename.
func TestPackScanPackwizFixtureWithRealAdapter(t *testing.T) {
	rec, err := pack.Scan(filepath.Join(root, "packwiz-pack"),
		pack.WithIndexReader(PackReader()), pack.WithIndexDir("."))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	var got []string
	for _, m := range rec.Mods {
		if m.From != "index" {
			t.Errorf("mod %+v: From = %q, want \"index\"", m, m.From)
		}
		got = append(got, m.FileName)
	}
	want := []string{
		"appleskin-forge-mc1.20.1-2.5.1.jar",
		"cloth-config-11.1.106-forge.jar",
		"jei-1.20.1-forge-15.3.0.4.jar",
		"sodium-fabric-0.5.3.jar",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mods = %v, want %v", got, want)
	}
	for _, m := range rec.Mods {
		if m.FileName == "appleskin-forge-mc1.20.1-2.5.1.jar" {
			if m.Modrinth == nil || m.Modrinth.Version != "2.5.1+mc1.20.1" {
				t.Errorf("appleskin Modrinth = %+v, want the TOML version, not the filename's", m.Modrinth)
			}
		}
	}
}
