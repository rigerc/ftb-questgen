package modindex

import (
	"path/filepath"
	"strings"
	"testing"
)

const root = "../../testdata/modindex"

func find(t *testing.T, ix *Index, file string) Entry {
	t.Helper()
	for _, e := range ix.Entries {
		if e.File == file {
			return e
		}
	}
	t.Fatalf("no entry with File = %q", file)
	return Entry{}
}

func TestLoadPackwizPack(t *testing.T) {
	ix, err := Load(filepath.Join(root, "packwiz-pack"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if ix.Layout != LayoutPackwizMods {
		t.Errorf("Layout = %v, want LayoutPackwizMods", ix.Layout)
	}
	if err := ix.Err(); err != nil {
		t.Errorf("Err() = %v, want nil", err)
	}
	// pack.toml lives outside mods/, the placeholder .jar is not .toml:
	// exactly the four metadata entries, ordered by file name in byte order.
	if len(ix.Entries) != 4 {
		t.Fatalf("len(Entries) = %d, want 4", len(ix.Entries))
	}
	var files []string
	for _, e := range ix.Entries {
		files = append(files, e.File)
	}
	want := []string{
		filepath.Join("mods", "appleskin.toml"),
		filepath.Join("mods", "cloth-config.toml"),
		filepath.Join("mods", "jei.toml"),
		filepath.Join("mods", "sodium.toml"),
	}
	for i := range want {
		if files[i] != want[i] {
			t.Errorf("Entries[%d].File = %q, want %q", i, files[i], want[i])
		}
	}

	// Versions come from the TOML fields, NOT from the filename: appleskin's
	// Modrinth version (2.5.1+mc1.20.1) deliberately differs from the
	// version embedded in its filename (2.5.1) only by the TOML suffix.
	ap := find(t, ix, filepath.Join("mods", "appleskin.toml"))
	if ap.Filename != "appleskin-forge-mc1.20.1-2.5.1.jar" {
		t.Errorf("Filename = %q", ap.Filename)
	}
	if ap.Name != "AppleSkin" || ap.Side != "both" {
		t.Errorf("Name/Side = %q/%q", ap.Name, ap.Side)
	}
	if ap.Modrinth == nil || ap.Modrinth.ModID != "u58Rm0RJ" || ap.Modrinth.Version != "2.5.1+mc1.20.1" {
		t.Errorf("Modrinth = %+v, want mod-id u58Rm0RJ version 2.5.1+mc1.20.1", ap.Modrinth)
	}
	if ap.CurseForge != nil {
		t.Errorf("CurseForge = %+v, want nil", ap.CurseForge)
	}
	if ap.ReleaseType != "release" || len(ap.Loaders) != 1 || ap.Loaders[0] != "forge" {
		t.Errorf("ReleaseType/Loaders = %q/%v", ap.ReleaseType, ap.Loaders)
	}
	if len(ap.MCVersions) != 1 || ap.MCVersions[0] != "1.20.1" {
		t.Errorf("MCVersions = %v", ap.MCVersions)
	}

	so := find(t, ix, filepath.Join("mods", "sodium.toml"))
	if so.Side != "client" {
		t.Errorf("sodium Side = %q, want client (from TOML, not the jar name)", so.Side)
	}
	if len(so.MCVersions) != 2 || so.MCVersions[1] != "1.20.2" {
		t.Errorf("sodium MCVersions = %v", so.MCVersions)
	}
	if so.Download.HashFormat != "sha512" || so.Download.Hash == "" || so.Download.URL == "" {
		t.Errorf("sodium Download = %+v", so.Download)
	}

	// CurseForge ids are integers, never a display string.
	je := find(t, ix, filepath.Join("mods", "jei.toml"))
	if je.CurseForge == nil || je.CurseForge.ProjectID != 238222 || je.CurseForge.FileID != 5555555 {
		t.Errorf("jei CurseForge = %+v, want project 238222 file 5555555 as ints", je.CurseForge)
	}
	if je.Modrinth != nil {
		t.Errorf("jei Modrinth = %+v, want nil", je.Modrinth)
	}
	if je.Download.URL != "" {
		t.Errorf("jei Download.URL = %q, want empty (mode = metadata:curseforge)", je.Download.URL)
	}

	cl := find(t, ix, filepath.Join("mods", "cloth-config.toml"))
	if cl.Modrinth != nil || cl.CurseForge != nil || cl.Loaders != nil {
		t.Errorf("cloth-config optional fields: %+v, want zero values", cl)
	}
}

func TestLoadPrismIndex(t *testing.T) {
	ix, err := Load(filepath.Join(root, "prism-instance"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if ix.Layout != LayoutPrismIndex {
		t.Errorf("Layout = %v, want LayoutPrismIndex", ix.Layout)
	}
	if len(ix.Entries) != 3 {
		t.Fatalf("len(Entries) = %d, want 3 (corrupt.toml must not be an entry)", len(ix.Entries))
	}
	so := find(t, ix, filepath.Join("mods", ".index", "sodium.toml"))
	if so.Filename != "sodium-fabric-0.5.3.jar" || so.Name != "Sodium" || so.Side != "client" {
		t.Errorf("sodium = %+v", so)
	}
	if so.ReleaseType != "release" || so.Loaders[0] != "fabric" || so.MCVersions[0] != "1.20.1" {
		t.Errorf("sodium x-prismlauncher fields = release:%q loaders:%v mc:%v", so.ReleaseType, so.Loaders, so.MCVersions)
	}
	if so.Modrinth == nil || so.Modrinth.Version != "mc1.20.1-0.5.3" {
		t.Errorf("sodium Modrinth = %+v", so.Modrinth)
	}
	je := find(t, ix, filepath.Join("mods", ".index", "jei.toml"))
	if je.CurseForge == nil || je.CurseForge.ProjectID != 238222 || je.CurseForge.FileID != 5555555 {
		t.Errorf("jei CurseForge = %+v", je.CurseForge)
	}
	cl := find(t, ix, filepath.Join("mods", ".index", "cloth-config.toml"))
	if cl.Modrinth != nil || cl.CurseForge != nil || cl.ReleaseType != "" || cl.Loaders != nil {
		t.Errorf("cloth-config optional fields = %+v, want zero", cl)
	}
}

// TestCorruptEntrySurfacesNoSilence proves the error path: the corrupt
// fixture file is reported on its own entry while the walk continues.
func TestCorruptEntrySurfacesNoSilence(t *testing.T) {
	ix, err := Load(filepath.Join(root, "prism-instance"))
	if err != nil {
		t.Fatalf("Load returned a structural error for a per-file problem: %v", err)
	}
	if len(ix.Errors) != 1 {
		t.Fatalf("len(Errors) = %d, want 1: %+v", len(ix.Errors), ix.Errors)
	}
	fe := ix.Errors[0]
	if !strings.HasSuffix(fe.File, filepath.Join("mods", ".index", "corrupt.toml")) {
		t.Errorf("Errors[0].File = %q", fe.File)
	}
	if !strings.Contains(fe.Err.Error(), "line 8") {
		t.Errorf("error should carry the source line, got: %v", fe.Err)
	}
	if ix.Err() == nil {
		t.Error("Err() must be non-nil when Errors is non-empty (no silent success)")
	}
	if !strings.Contains(ix.Err().Error(), "corrupt.toml") {
		t.Errorf("Err() should name the failing file: %v", ix.Err())
	}
}

// TestMissingFilenameIsEntryError: a well-formed TOML file that is not a
// valid index entry (no filename key) is an error on that entry, not a
// silently empty result.
func TestMissingFilenameIsEntryError(t *testing.T) {
	dir := t.TempDir()
	mods := filepath.Join(dir, "mods")
	write := func(name, content string) {
		t.Helper()
		if err := writeFile(filepath.Join(mods, name), content); err != nil {
			t.Fatal(err)
		}
	}
	write("no-filename.toml", "name = \"Mystery\"\nside = \"both\"\n")
	write("wrong-type.toml", "name = \"M\"\nfilename = 12345\n")
	write("good.toml", "name = \"G\"\nfilename = \"g.jar\"\n")
	write("bad-update.toml", "filename = \"b.jar\"\n\n[update]\n[update.modrinth]\nversion = \"v1\"\n")
	write("bad-list.toml", "filename = \"c.jar\"\nx-prismlauncher-loaders = [\"fabric\", 7]\n")
	write("string-int-cf.toml", "filename = \"d.jar\"\n\n[update]\n[update.curseforge]\nproject-id = \"238222\"\nfile-id = 5\n")

	ix, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(ix.Entries) != 1 || ix.Entries[0].Filename != "g.jar" {
		t.Errorf("Entries = %+v, want only good.jar", ix.Entries)
	}
	if len(ix.Errors) != 5 {
		t.Fatalf("len(Errors) = %d, want 5: %+v", len(ix.Errors), ix.Errors)
	}
	var msgs []string
	for _, fe := range ix.Errors {
		msgs = append(msgs, fe.File+": "+fe.Err.Error())
	}
	joined := strings.Join(msgs, "\n")
	for _, want := range []string{
		"no-filename.toml", "wrong-type.toml", "bad-update.toml", "bad-list.toml", "string-int-cf.toml",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected an error naming %s, got:\n%s", want, joined)
		}
	}
}

// TestLoadOrderingByteOrder proves entries are sorted by raw bytes, not by
// case-folding or locale: 'B' < 'Z' < 'a' in byte order.
func TestLoadOrderingByteOrder(t *testing.T) {
	dir := t.TempDir()
	mods := filepath.Join(dir, "mods")
	for i, name := range []string{"alpha", "Zeta", "Beta"} {
		if err := writeFile(filepath.Join(mods, name+".toml"), "filename = \"m"+string(rune('0'+i))+".jar\"\n"); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	var got []string
	for _, e := range ix.Entries {
		got = append(got, filepath.Base(e.File))
	}
	want := []string{"Beta.toml", "Zeta.toml", "alpha.toml"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want byte order %v", got, want)
		}
	}
	// Deterministic across loads.
	ix2, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for i := range ix.Entries {
		if ix.Entries[i].File != ix2.Entries[i].File {
			t.Errorf("non-deterministic ordering across loads at %d", i)
		}
	}
}

// TestUnknownKeysIgnored documents the decision: keys outside the field
// checklist are ignored, deliberately — this reader produces knowledge for
// the store, it never re-emits TOML, so preserved unknowns would be dead
// weight. Known-but-unneeded keys (packwiz's download.mode) fall under the
// same decision.
func TestUnknownKeysIgnored(t *testing.T) {
	dir := t.TempDir()
	mods := filepath.Join(dir, "mods")
	src := `name = "Sodium"
filename = "sodium-fabric-0.5.3.jar"
side = "client"
totally-unknown = "whatever"
some-list = [1, 2, 3]

[download]
hash-format = "sha512"
hash = "abc"
mode = "metadata:curseforge"

[update]
[update.modrinth]
mod-id = "AANobbMI"
version = "mc1.20.1-0.5.3"
extra-key = true
`
	if err := writeFile(filepath.Join(mods, "sodium.toml"), src); err != nil {
		t.Fatal(err)
	}
	ix, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(ix.Errors) != 0 {
		t.Fatalf("Errors = %+v, want none", ix.Errors)
	}
	e := find(t, ix, filepath.Join("mods", "sodium.toml"))
	if e.Download.HashFormat != "sha512" {
		t.Errorf("Download.HashFormat = %q", e.Download.HashFormat)
	}
	if e.Modrinth == nil || e.Modrinth.ModID != "AANobbMI" {
		t.Errorf("Modrinth = %+v", e.Modrinth)
	}
}

func TestLoadNoModsDirIsAnError(t *testing.T) {
	dir := t.TempDir()
	_, err := Load(dir)
	if err == nil {
		t.Fatal("a root without mods/ must error, not return a silent empty result")
	}
	if !strings.Contains(err.Error(), "mods") {
		t.Errorf("error should name the missing layout: %v", err)
	}
}

func TestLoadUnreadableEntryFile(t *testing.T) {
	dir := t.TempDir()
	mods := filepath.Join(dir, "mods")
	if err := writeFile(filepath.Join(mods, "unreadable.toml"), "filename = \"x.jar\"\n"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(mods, "unreadable.toml")
	if err := makeUnreadable(path); err != nil {
		t.Skipf("cannot make file unreadable here: %v", err)
	}
	ix, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(ix.Errors) != 1 || !strings.HasSuffix(ix.Errors[0].File, "unreadable.toml") {
		t.Errorf("Errors = %+v, want one error naming unreadable.toml", ix.Errors)
	}
	if ix.Err() == nil || !strings.Contains(ix.Err().Error(), "unreadable.toml") {
		t.Errorf("Err() = %v", ix.Err())
	}
}

// TestFixtureSyntaxValid walks every committed .toml under testdata/modindex
// with the raw parser: only the deliberate corrupt fixture may fail. This
// catches fixtures that drift out of the supported subset.
func TestFixtureSyntaxValid(t *testing.T) {
	for _, dir := range []string{filepath.Join(root, "packwiz-pack"), filepath.Join(root, "prism-instance")} {
		ix, err := Load(dir)
		if err != nil {
			t.Fatalf("Load(%s): %v", dir, err)
		}
		if dir == filepath.Join(root, "packwiz-pack") && len(ix.Errors) != 0 {
			t.Errorf("packwiz-pack: Errors = %+v, want none", ix.Errors)
		}
	}
}
