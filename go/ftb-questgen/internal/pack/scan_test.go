package pack

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// stubIndexReader stands in for internal/modindex, which owns real TOML
// parsing. It reads simple `key = "value"` metadata lines — the shape the
// corrupt-TOML degradation contract (ftb-ques-sc6) needs: one file failing
// must not stop the others. Like the real PackReader it skips names that
// are not .toml (the "not a mod entry" convention), so a jar sitting in the
// walked directory is not fed to the key=value parser.
type stubIndexReader struct{}

func (stubIndexReader) DirName() string { return ".index" }

func (stubIndexReader) ReadFile(name string, data []byte) (Mod, error) {
	var mod Mod
	if !strings.HasSuffix(name, ".toml") {
		return Mod{}, nil // not metadata (jars and anything else)
	}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return Mod{}, fmt.Errorf("line %d: not `key = \"value\"`", i+1)
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"`)
		switch key {
		case "filename":
			mod.FileName = value
		case "name":
			mod.Name = value
		}
	}
	if mod.FileName == "" {
		return Mod{}, nil // not a mod entry
	}
	return mod, nil
}

// TestScanCorruptIndexFileWarnsAndContinues (ftb-ques-sc6): one corrupt
// metadata file among valid ones is a warning naming the file, and the
// scan still succeeds with the valid entries.
func TestScanCorruptIndexFileWarnsAndContinues(t *testing.T) {
	root := fixture(t, "scan", "corrupt-index")
	rec, err := Scan(root, WithIndexReader(stubIndexReader{}))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if rec.Source != SourcePrism {
		t.Errorf("source = %q, want %q", rec.Source, SourcePrism)
	}
	var corrupt []string
	for _, w := range rec.Warnings {
		if strings.Contains(w, "corrupt.toml") {
			corrupt = append(corrupt, w)
		}
	}
	if len(corrupt) != 1 {
		t.Fatalf("warnings = %v, want exactly one naming corrupt.toml", rec.Warnings)
	}
	if !strings.Contains(corrupt[0], filepath.Join("mods", ".index", "corrupt.toml")) {
		t.Errorf("warning %q does not name the file's path", corrupt[0])
	}
	// The valid entries survived; the unindexed jar did not sneak in.
	var got []string
	for _, m := range rec.Mods {
		if m.From != "index" {
			t.Errorf("mod %+v: From = %q, want \"index\" (jars must not be listed when metadata claims the pack)", m, m.From)
		}
		got = append(got, m.FileName)
	}
	want := []string{"jei-1.20.1-forge-15.3.0.4.jar", "torchmaster-3.3.1.jar"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mods = %v, want %v (sorted, corrupt file skipped)", got, want)
	}
}

// TestScanIndexDirWithoutReaderFallsBackToJars: a present .index with no
// reader registered is a warning plus jar-filename degradation — never an
// error, never silence (ftb-ques-sc6).
func TestScanIndexDirWithoutReaderFallsBackToJars(t *testing.T) {
	rec, err := Scan(fixture(t, "scan", "corrupt-index"))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	var noted bool
	for _, w := range rec.Warnings {
		if strings.Contains(w, ".index") && strings.Contains(w, "no reader registered") {
			noted = true
		}
	}
	if !noted {
		t.Errorf("warnings = %v, want one noting the unhandled .index", rec.Warnings)
	}
	var jars []string
	for _, m := range rec.Mods {
		if m.From != "jars" {
			t.Errorf("mod %+v: From = %q, want \"jars\"", m, m.From)
		}
		jars = append(jars, m.FileName)
	}
	want := []string{"placebo-not-indexed.jar"}
	if !reflect.DeepEqual(jars, want) {
		t.Errorf("mods = %v, want %v (metadata files are not mods)", jars, want)
	}
}

// TestScanJarFallbackWithoutIndex (ftb-ques-sc6): .index absent with a
// populated mods/ — the scan succeeds from jar filenames and, since the
// metadata was simply absent (not broken), emits no warnings.
func TestScanJarFallbackWithoutIndex(t *testing.T) {
	rec, err := Scan(fixture(t, "scan", "prism-no-index"))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(rec.Warnings) != 0 {
		t.Errorf("warnings = %v, want none: absent optional metadata degrades silently", rec.Warnings)
	}
	if rec.Manifest == nil || rec.Manifest.Name != "" {
		t.Errorf("manifest = %+v, want mmc-pack.json read with no name (instance.cfg absent)", rec.Manifest)
	}
	var got []string
	for _, m := range rec.Mods {
		if m.From != "jars" {
			t.Errorf("mod %+v: From = %q, want \"jars\"", m, m.From)
		}
		got = append(got, m.FileName)
	}
	want := []string{"jei-1.21.1-forge-19.21.1.jar", "torchmaster-3.3.1.jar"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mods = %v, want %v (byte-order sorted)", got, want)
	}
}

// TestScanDetectedManifestUnreadableIsError (ftb-ques-sc6): a detected
// mmc-pack.json that cannot be read is an error — not a silently empty
// result. The peek claims it (see TestPeekTruncatedManifestStillClaims),
// so detection must not quietly un-detect it.
func TestScanDetectedManifestUnreadableIsError(t *testing.T) {
	root := fixture(t, "scan", "mmc-unreadable")
	det, err := Detect(root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if det.Source != SourcePrism {
		t.Fatalf("detection source = %q, want %q: the truncated manifest must still claim", det.Source, SourcePrism)
	}
	rec, err := Scan(root)
	if err == nil {
		t.Fatalf("Scan returned no error, record = %+v", rec)
	}
	if rec != nil {
		t.Errorf("Scan returned a record %+v alongside the error; want nil on failure", rec)
	}
	if !strings.Contains(err.Error(), "mmc-pack.json") || !strings.Contains(err.Error(), "unreadable") {
		t.Errorf("error = %v, want it to name the unreadable manifest", err)
	}
}

// TestScanDetectedCFManifestUnreadableIsError: same contract for the
// CurseForge manifest (ftb-ques-sc6).
func TestScanDetectedCFManifestUnreadableIsError(t *testing.T) {
	root := fixture(t, "scan", "cf-unreadable")
	det, err := Detect(root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if det.Source != SourceCurseForgeManifest {
		t.Fatalf("detection source = %q, want %q", det.Source, SourceCurseForgeManifest)
	}
	rec, err := Scan(root)
	if err == nil {
		t.Fatalf("Scan returned no error, record = %+v", rec)
	}
	if rec != nil {
		t.Errorf("Scan returned a record %+v alongside the error; want nil on failure", rec)
	}
	if !strings.Contains(err.Error(), "manifest.json") || !strings.Contains(err.Error(), "unreadable") {
		t.Errorf("error = %v, want it to name the unreadable manifest", err)
	}
}

// TestScanCurseForgeInstanceMods: installedAddons become mod entries from
// the metadata source, with manifest metadata parsed alongside.
func TestScanCurseForgeInstanceMods(t *testing.T) {
	rec, err := Scan(fixture(t, "detect", "cf-instance"))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	man := rec.Manifest
	if man == nil || man.Name != "CF Instance Fixture" || man.GameVersion != "1.20.1" || man.Loader != "Forge 47.3.0" {
		t.Errorf("manifest = %+v, want name/gameVersion/loader parsed", man)
	}
	var got []string
	for _, m := range rec.Mods {
		if m.From != string(SourceCurseForgeInstance) {
			t.Errorf("mod %+v: From = %q, want %q", m, m.From, SourceCurseForgeInstance)
		}
		if m.FileName == "" || m.ProjectID == 0 {
			t.Errorf("mod %+v: metadata entry missing file/id", m)
		}
		got = append(got, m.FileName)
	}
	want := []string{"jei-1.20.1-forge-15.3.0.4.jar", "torchmaster-3.3.1.jar"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mods = %v, want %v", got, want)
	}
}

// TestScanCurseForgeManifestFiles: an export names its mods by CurseForge
// id (no filenames), and the entries carry the required flag.
func TestScanCurseForgeManifestFiles(t *testing.T) {
	rec, err := Scan(fixture(t, "detect", "cf-manifest"))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if rec.Manifest == nil || rec.Manifest.Name != "CF Manifest Fixture" || rec.Manifest.GameVersion != "1.21.1" {
		t.Errorf("manifest = %+v, want name/mcVersion parsed", rec.Manifest)
	}
	if len(rec.Mods) != 2 {
		t.Fatalf("mods = %+v, want 2 manifest file entries", rec.Mods)
	}
	m := rec.Mods[0]
	if m.From != string(SourceCurseForgeManifest) || m.ProjectID != 238222 || m.FileID != 5107415 || !m.Required || m.FileName != "" {
		t.Errorf("first entry = %+v, want projectID/fileID/required set and no filename", m)
	}
}

// TestScanPrismComponentsAndName: mmc-pack components (sorted by uid) plus
// the instance.cfg name.
func TestScanPrismComponentsAndName(t *testing.T) {
	rec, err := Scan(fixture(t, "detect", "prism"))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	man := rec.Manifest
	if man == nil || man.Name != "Prism Fixture Pack" || man.GameVersion != "1.21.1" || man.Loader != "Forge 21.1.57" {
		t.Errorf("manifest = %+v, want instance.cfg name, game and loader from components", man)
	}
	want := []Component{{UID: "net.minecraft", Version: "1.21.1"}, {UID: "net.minecraftforge", Version: "21.1.57"}}
	if !reflect.DeepEqual(man.Components, want) {
		t.Errorf("components = %+v, want %+v (uid byte order)", man.Components, want)
	}
	if len(rec.Mods) != 0 {
		t.Errorf("mods = %+v, want none: the fixture has no mods directory and components are not mods", rec.Mods)
	}
}

// TestScanPrismMinecraftLayout: current Prism instances keep the game dir
// at <instance>/minecraft — dni verification against real instances
// (2026-12-10) found the old .minecraft-only chain silently scanned zero
// mods there. The chain must resolve minecraft/mods first, and the indexed
// metadata must win over the jar listing.
func TestScanPrismMinecraftLayout(t *testing.T) {
	rec, err := Scan(fixture(t, "scan", "prism-minecraft-layout"),
		WithIndexReader(stubIndexReader{}))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if rec.Source != SourcePrism {
		t.Errorf("source = %q, want %q", rec.Source, SourcePrism)
	}
	var got []string
	for _, m := range rec.Mods {
		if m.From != "index" {
			t.Errorf("mod %s came from %q, want the .index metadata", m.FileName, m.From)
		}
		got = append(got, m.FileName)
	}
	if !reflect.DeepEqual(got, []string{"jei-1.20.1-forge-15.3.0.4.jar", "torchmaster-3.3.1.jar"}) {
		t.Errorf("mods = %v, want the indexed entries from minecraft/mods/.index", got)
	}
}

// TestScanWalksUpAndUsesChildModsDir: pointing Scan at a Prism instance's
// .minecraft resolves the root above it and still finds the jars in the
// child mods directory.
func TestScanWalksUpAndUsesChildModsDir(t *testing.T) {
	rec, err := Scan(fixture(t, "detect", "prism-child", ".minecraft"))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if rec.Root != fixture(t, "detect", "prism-child") {
		t.Errorf("root = %q, want the instance root", rec.Root)
	}
	if rec.Source != SourcePrism {
		t.Errorf("source = %q, want %q", rec.Source, SourcePrism)
	}
	var got []string
	for _, m := range rec.Mods {
		got = append(got, m.FileName)
	}
	if !reflect.DeepEqual(got, []string{"jei-1.21.1-forge-19.21.1.jar"}) {
		t.Errorf("mods = %v, want the jar listing from .minecraft/mods", got)
	}
}

// TestScanJarsOnlyWithoutManifest: no manifest anywhere — Scan still
// lists the jars, with a warning that says what it could not do
// (no silent success).
func TestScanJarsOnlyWithoutManifest(t *testing.T) {
	root := fixture(t, "scan", "jars-only")
	rec, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if rec.Source != SourceUnknown {
		t.Errorf("source = %q, want %q", rec.Source, SourceUnknown)
	}
	if rec.Manifest != nil {
		t.Errorf("manifest = %+v, want nil", rec.Manifest)
	}
	if len(rec.Warnings) != 1 || !strings.Contains(rec.Warnings[0], root) || !strings.Contains(rec.Warnings[0], "jar filenames") {
		t.Errorf("warnings = %v, want exactly the jar-filenames-only notice naming the probed dir", rec.Warnings)
	}
	var got []string
	for _, m := range rec.Mods {
		if m.From != "jars" {
			t.Errorf("mod %+v: From = %q, want \"jars\"", m, m.From)
		}
		got = append(got, m.FileName)
	}
	want := []string{"create-6.0.4.jar", "emi-1.21.1.jar"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mods = %v, want %v", got, want)
	}
}

// TestScanMissingModsDir: a pack whose mods directory does not exist does
// not fail — the manifest may carry the whole pack on its own.
func TestScanMissingModsDir(t *testing.T) {
	rec, err := Scan(fixture(t, "detect", "cf-manifest"))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(rec.Mods) != 2 {
		t.Errorf("mods = %+v, want the 2 manifest entries without jar listing", rec.Mods)
	}
}

// TestScanCaseCollisionIsError: two jar filenames differing only in case
// are a portable-output hard error naming both. Skipped on
// case-insensitive filesystems, where the pair cannot exist at all.
func TestScanCaseCollisionIsError(t *testing.T) {
	root := t.TempDir()
	mods := filepath.Join(root, "mods")
	if err := os.MkdirAll(mods, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"CollisionProbe.jar", "collisionprobe.jar"} {
		if err := os.WriteFile(filepath.Join(mods, name), []byte("probe"), 0o644); err != nil {
			t.Skipf("filesystem is case-insensitive (%v); the collision fixture cannot exist here", err)
		}
	}
	if _, err := os.Stat(filepath.Join(mods, "collisionprobe.jar")); err != nil {
		t.Skipf("filesystem is case-insensitive; the collision fixture cannot exist here")
	}
	rec, err := Scan(root)
	if err == nil {
		t.Fatalf("Scan returned no error, record = %+v", rec)
	}
	if rec != nil {
		t.Errorf("Scan returned a record %+v alongside the error; want nil on failure", rec)
	}
	if !strings.Contains(err.Error(), "collisionprobe.jar") || !strings.Contains(err.Error(), "CollisionProbe.jar") {
		t.Errorf("error = %v, want it to name both colliding files", err)
	}
}

// TestScanDeterministic: the same pack scans to an equal record twice
// (sorted output, no enumeration order in the record).
func TestScanDeterministic(t *testing.T) {
	for _, args := range []struct {
		dir    string
		option []Option
	}{
		{fixture(t, "scan", "corrupt-index"), []Option{WithIndexReader(stubIndexReader{})}},
		{fixture(t, "detect", "prism-and-cf"), nil},
		{fixture(t, "detect", "cf-manifest"), nil},
	} {
		a, err := Scan(args.dir, args.option...)
		if err != nil {
			t.Fatalf("Scan(%s): %v", args.dir, err)
		}
		b, err := Scan(args.dir, args.option...)
		if err != nil {
			t.Fatalf("Scan(%s) rerun: %v", args.dir, err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Errorf("Scan(%s) is not deterministic:\nfirst  = %+v\nsecond = %+v", args.dir, a, b)
		}
	}
}

// TestScanMissingDir: scanning a path that does not exist is an error.
func TestScanMissingDir(t *testing.T) {
	if _, err := Scan(filepath.Join("testdata", "pack", "does-not-exist")); err == nil {
		t.Fatal("Scan of a missing directory returned no error")
	}
}

// TestIndexReaderSkipConvention: an IndexReader returning an empty
// FileName marks a non-mod file, which Scan skips without a warning.
func TestIndexReaderSkipConvention(t *testing.T) {
	root := t.TempDir()
	mods := filepath.Join(root, "mods", ".index")
	if err := os.MkdirAll(mods, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mods, "promo.png"), []byte("not a mod entry"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mmc-pack.json"), []byte(`{"components": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	reader := skipReader{dirName: ".index"}
	rec, err := Scan(root, WithIndexReader(reader))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(rec.Mods) != 0 {
		t.Errorf("mods = %+v, want none: the skipped file is not a mod", rec.Mods)
	}
	if len(rec.Warnings) != 0 {
		t.Errorf("warnings = %v, want none: skipping is not a per-file error", rec.Warnings)
	}
}

// skipReader is an IndexReader whose ReadFile never yields a mod entry.
type skipReader struct{ dirName string }

func (r skipReader) DirName() string                              { return r.dirName }
func (skipReader) ReadFile(name string, data []byte) (Mod, error) { return Mod{}, nil }

// packwizFixture builds a packwiz pack-root layout: per-mod .toml files
// directly in mods/, next to the jars (no mods/.index).
func packwizFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mods := filepath.Join(root, "mods")
	if err := os.MkdirAll(mods, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(mods, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("alpha.toml", "filename = \"alpha-1.0.jar\"\nname = \"Alpha\"\n")
	write("beta.toml", "filename = \"beta-2.0.jar\"\nname = \"Beta\"\n")
	write("gamma-3.0.jar", "PK\x03\x04 placeholder jar bytes")
	return root
}

// TestScanPackwizLayoutWithIndexDir (ftb-ques-f54): a packwiz pack root
// keeps its per-mod .toml files directly in mods/, not in mods/.index, so
// scanning one with a reader needs WithIndexDir(".") — the walked metadata
// directory is mods/ itself, the .toml entries load, and the jar next to
// them is skipped by the reader (not metadata), not listed as a jar.
func TestScanPackwizLayoutWithIndexDir(t *testing.T) {
	root := packwizFixture(t)
	rec, err := Scan(root, WithIndexReader(stubIndexReader{}), WithIndexDir("."))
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
	want := []string{"alpha-1.0.jar", "beta-2.0.jar"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mods = %v, want %v (the raw jar is not an entry)", got, want)
	}
}

// TestScanPackwizLayoutWithoutIndexDirDoesNotMisWalk (ftb-ques-f54): with
// the default .index directory name, the packwiz layout's metadata is never
// walked — Scan degrades silently to jar filenames instead of mis-walking
// mods/ as if it were an .index. Callers opt into the packwiz layout with
// WithIndexDir("."); the default stays the Prism layout.
func TestScanPackwizLayoutWithoutIndexDirDoesNotMisWalk(t *testing.T) {
	root := packwizFixture(t)
	rec, err := Scan(root, WithIndexReader(stubIndexReader{}))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	var got []string
	for _, m := range rec.Mods {
		if m.From != "jars" {
			t.Errorf("mod %+v: From = %q, want \"jars\" (no .index: silent jar fallback)", m, m.From)
		}
		got = append(got, m.FileName)
	}
	if !reflect.DeepEqual(got, []string{"gamma-3.0.jar"}) {
		t.Errorf("mods = %v, want only the jar filename fallback", got)
	}
}

// TestIndexReaderPerFileReadError: an unreadable metadata file (read
// fails, not just parse) is also a per-file warning, not an abort.
func TestIndexReaderPerFileReadError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root: an unreadable file cannot be created")
	}
	root := t.TempDir()
	mods := filepath.Join(root, "mods", ".index")
	if err := os.MkdirAll(mods, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mmc-pack.json"), []byte(`{"components": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	trouble := filepath.Join(mods, "trouble.toml")
	if err := os.WriteFile(trouble, []byte("filename = \"x.jar\"\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(trouble, 0o644) // let t.TempDir cleanup work
	rec, err := Scan(root, WithIndexReader(stubIndexReader{}))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(rec.Warnings) != 1 || !strings.Contains(rec.Warnings[0], "trouble.toml") {
		t.Errorf("warnings = %v, want one naming trouble.toml", rec.Warnings)
	}
}
