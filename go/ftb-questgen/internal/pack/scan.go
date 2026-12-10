package pack

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// IndexReader reads one per-mod metadata file from an optional metadata
// directory (Prism Launcher's mods/.index, packwiz packs). TOML parsing
// belongs to internal/modindex, which implements this interface with
// PackReader (packreader.go there; this package never imports modindex —
// the adapter lives on the reader side, so the dependency direction is
// readers → pack). Pack owns the directory walking and the degradation
// policy, the reader owns one file.
type IndexReader interface {
	// DirName names the metadata directory, relative to the mods
	// directory; pack.WithIndexDir overrides it per scan (the packwiz
	// pack-root layout keeps its .toml files directly in mods/ and needs
	// WithIndexDir(".")).
	DirName() string
	// ReadFile parses one metadata file. Errors are per-file: Scan records
	// them as warnings naming the file and keeps scanning the rest.
	// Returning a Mod with an empty FileName means "not a mod entry";
	// Scan skips it without a warning.
	ReadFile(name string, data []byte) (Mod, error)
}

// Option customises a Scan run.
type Option func(*scanConfig)

type scanConfig struct {
	modsDir       string
	modsDirGiven  bool
	index         IndexReader
	indexDir      string
	indexDirGiven bool
}

// WithModsDir sets the mods directory, relative to the pack root. Default
// "mods", with a documented per-source fallback chain (see chooseModsDir).
func WithModsDir(name string) Option {
	return func(c *scanConfig) { c.modsDir, c.modsDirGiven = name, true }
}

// WithIndexReader registers the per-mod metadata reader (internal/modindex
// in production). Without one, a present metadata directory is skipped with
// a warning and Scan falls back to jar filenames.
func WithIndexReader(r IndexReader) Option {
	return func(c *scanConfig) { c.index = r }
}

// WithIndexDir overrides the metadata directory name, relative to the mods
// directory. The default is the reader's DirName() — ".index" for
// modindex.PackReader, the Prism convention.
//
// The override exists for the packwiz pack-root layout: there the per-mod
// .toml files sit directly in mods/, not in mods/.index, so scanning a
// packwiz pack with a reader needs WithIndexDir(".") — without it the walk
// looks for mods/.index, finds nothing, and degrades silently to jar
// filenames (the metadata is skipped, never mis-walked).
func WithIndexDir(name string) Option {
	return func(c *scanConfig) { c.indexDir, c.indexDirGiven = name, true }
}

// RunRecord is the result of a Scan. It always describes what was scanned;
// per-file and per-source problems are warnings, and one bad file never
// aborts the run.
type RunRecord struct {
	// Root is the pack root that was scanned — the detected root, which can
	// be an ancestor of the directory passed to Scan.
	Root string
	// Source is the detected pack source; "unknown" when no manifest
	// claimed (Scan then warns and lists jar filenames only).
	Source Source
	// Manifest is the strict read of the claimed manifest, nil when no
	// manifest was detected.
	Manifest *Manifest
	// Mods lists the pack's mods, sorted by (From, FileName, Name, ids) in
	// byte order. See Mod.From for where each entry came from.
	Mods []Mod
	// Warnings are per-file and per-source problems that did not stop the
	// scan, each "<path or name>: <what>". Sorted, byte order.
	Warnings []string
}

// Scan builds a RunRecord for the pack containing dir. It degrades per file
// and per source (the anti-pattern this fixes is a scan where one
// unparseable metadata file aborted the whole pack load, and a missing
// optional metadata dir was a hard error):
//
//   - the manifest that Detect claimed is read strictly; detected but
//     unreadable is an error (no silent success);
//   - optional metadata (mods/.index via IndexReader, instance.cfg) is
//     absent → the next-best source is used silently; unreadable per file
//     → a warning naming the file, and the scan continues;
//   - with no metadata at all, mod entries come from jar filenames in the
//     mods directory (full jar scanning is M7);
//   - no manifest detected → warning, then a jar-filename-only scan.
//
// Scan returns a non-nil error only when the run cannot proceed honestly:
// the probed path is unusable, the detected manifest is unreadable, or the
// jar listing has a case-insensitive filename collision (a portable-output
// hard error — the pair cannot coexist on macOS/Windows, so what a
// case-sensitive filesystem happens to keep must not be trusted).
func Scan(dir string, opts ...Option) (*RunRecord, error) {
	cfg := scanConfig{modsDir: "mods"}
	for _, o := range opts {
		o(&cfg)
	}

	det, err := Detect(dir)
	if err != nil {
		return nil, err
	}
	rec := &RunRecord{Root: det.Root, Source: det.Source}

	if det.Source == SourceUnknown {
		rec.Warnings = append(rec.Warnings, fmt.Sprintf(
			"no recognized pack manifest at or above %s (priority: %s); scanning jar filenames only",
			dir, sourcePriority))
	} else {
		// The manifest was detected: reading it is mandatory. This is the
		// load-bearing error path — never return a silently empty record
		// for a pack we just claimed.
		data, err := os.ReadFile(det.ManifestPath)
		if err != nil {
			return nil, fmt.Errorf("pack: detected %s manifest %s is unreadable: %w",
				det.Source, det.ManifestPath, err)
		}
		man, mods, err := readManifest(det.Source, det.ManifestPath, data)
		if err != nil {
			return nil, err
		}
		rec.Manifest = man
		rec.Mods = mods

		// Prism's mmc-pack.json carries no pack name; instance.cfg does.
		// Optional: absent is fine, unreadable is a warning.
		if det.Source == SourcePrism {
			name, err := readInstanceCfg(filepath.Join(det.Root, "instance.cfg"))
			switch {
			case err == nil:
				man.Name = name
			case errors.Is(err, fs.ErrNotExist):
				// absent optional metadata: degrade silently
			default:
				rec.Warnings = append(rec.Warnings,
					filepath.Join(det.Root, "instance.cfg")+": "+err.Error())
			}
		}
	}

	// Mod entries. mmc-pack.json never names mods; the CurseForge sources
	// do, and fall back to jar filenames only when they named none.
	if det.Source == SourceUnknown || det.Source == SourcePrism || len(rec.Mods) == 0 {
		modsPath := chooseModsDir(det, cfg)
		if err := scanMods(rec, cfg, modsPath); err != nil {
			return nil, err
		}
	}
	sortMods(rec.Mods)
	sort.Strings(rec.Warnings)
	return rec, nil
}

// chooseModsDir picks the mods directory for a scan. An explicitly given
// --mods dir is honoured exactly. The default is "mods" under the pack
// root, with a documented per-source fallback chain — the first directory
// that exists wins, so the choice is deterministic:
//
//	prism                  mods → .minecraft/mods   (one-six instance layout)
//	curseforge-manifest    mods → overrides/mods    (export layout)
//	everything else        mods
//
// When none exists, the default "mods" is returned so diagnostics name the
// conventional place.
//
// The Prism chain is evidence-pinned (dni verification against real
// instances, 2026-12-10): current Prism puts the game dir at
// <instance>/minecraft/mods — the older MultiMC/Prism <instance>/.minecraft
// layout is kept as a compatibility fallback behind it.
func chooseModsDir(det Detection, cfg scanConfig) string {
	if cfg.modsDirGiven {
		return filepath.Join(det.Root, cfg.modsDir)
	}
	chain := []string{cfg.modsDir}
	switch det.Source {
	case SourcePrism:
		chain = append(chain,
			filepath.Join("minecraft", "mods"),  // current Prism layout
			filepath.Join(".minecraft", "mods")) // legacy MultiMC layout
	case SourceCurseForgeManifest:
		chain = append(chain, filepath.Join("overrides", "mods"))
	}
	for _, dir := range chain {
		if path := filepath.Join(det.Root, dir); dirExists(path) {
			return path
		}
	}
	return filepath.Join(det.Root, cfg.modsDir)
}

// scanMods fills the mod list from the mods directory: per-mod metadata
// when a reader is registered and the directory exists, jar filenames
// otherwise. Absent optional metadata degrades silently; unreadable
// optional metadata warns per file and continues. It fails only on the
// hard case-insensitive filename collision (see listJars).
func scanMods(rec *RunRecord, cfg scanConfig, modsPath string) error {
	entries, err := os.ReadDir(modsPath)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			rec.Warnings = append(rec.Warnings, fmt.Sprintf("%s: cannot list: %v", modsPath, err))
		}
		// No mods directory at all (or an unreadable one, warned above):
		// visible in the record, not an error — the manifest may
		// legitimately carry the whole pack on its own.
		return nil
	}

	if cfg.index != nil {
		// Default to the reader's own directory; WithIndexDir overrides
		// (the packwiz pack-root layout keeps its metadata in mods/
		// itself, needing WithIndexDir(".")).
		dirName := cfg.index.DirName()
		if cfg.indexDirGiven {
			dirName = cfg.indexDir
		}
		if dirName != "" && scanIndexDir(rec, cfg, modsPath, dirName) {
			return nil
		}
		// A metadata directory that is absent (the packwiz layout seen
		// with the default .index name) degrades silently to jars.
	} else if dirExists(filepath.Join(modsPath, ".index")) {
		// Metadata is present but no reader was registered: say so, then
		// degrade to the next-best source. ".index" is the Prism
		// convention; a reader that names its own directory makes this
		// check unnecessary.
		rec.Warnings = append(rec.Warnings,
			filepath.Join(modsPath, ".index")+": metadata present but no reader registered; falling back to jar filenames")
	}
	return listJars(rec, modsPath, entries)
}

// scanIndexDir walks one metadata directory (default the reader's
// DirName(), or the WithIndexDir override) and fills the mod list from it:
// every regular file is read and handed to the reader; the reader's
// per-file errors become warnings naming the file and the scan continues;
// an entry with an empty FileName is "not a mod entry" and is skipped
// silently. A metadata directory that is present but unreadable as a whole
// warns once. It returns true when the metadata directory was walked (or
// its absence of reading was recorded), and false when it does not exist —
// the caller then degrades silently to jar filenames.
func scanIndexDir(rec *RunRecord, cfg scanConfig, modsPath, dirName string) bool {
	idxPath := filepath.Join(modsPath, dirName)
	idxEntries, err := os.ReadDir(idxPath)
	switch {
	case err == nil:
		for _, e := range idxEntries { // ReadDir order is sorted; keep it
			if !e.Type().IsRegular() {
				continue // symlinks are never followed
			}
			path := filepath.Join(idxPath, e.Name())
			data, err := os.ReadFile(path)
			if err != nil {
				rec.Warnings = append(rec.Warnings, path+": "+err.Error())
				continue
			}
			mod, err := cfg.index.ReadFile(e.Name(), data)
			if err != nil {
				// Per-file degradation: warn naming the file, keep the
				// rest of the metadata.
				rec.Warnings = append(rec.Warnings, path+": "+err.Error())
				continue
			}
			if mod.FileName == "" {
				continue // not a mod entry
			}
			mod.From = "index"
			rec.Mods = append(rec.Mods, mod)
		}
		return true
	case !errors.Is(err, fs.ErrNotExist):
		rec.Warnings = append(rec.Warnings, fmt.Sprintf("%s: cannot list metadata: %v", idxPath, err))
		return true
	}
	// fs.ErrNotExist: metadata dir absent — caller degrades to jars.
	return false
}

// listJars appends the jar filenames of the mods directory as the
// fallback mod source. Filename walking only: full jar scanning (contents,
// nested jars) is M7. It returns an error only for the case-insensitive
// filename collision: a portable-output hard error — the pair cannot
// coexist on macOS/Windows, so whichever file a case-sensitive filesystem
// happens to keep must not be silently trusted.
func listJars(rec *RunRecord, modsPath string, entries []fs.DirEntry) error {
	var names []string
	seen := make(map[string]string, len(entries)) // lower-case → first name
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue // symlinks are never followed
		}
		name := e.Name()
		if !strings.EqualFold(filepath.Ext(name), ".jar") {
			continue
		}
		lower := strings.ToLower(name)
		if first, dup := seen[lower]; dup {
			a, b := first, name
			if a > b {
				a, b = b, a
			}
			return fmt.Errorf("pack: case-insensitive filename collision in %s: %q and %q", modsPath, a, b)
		}
		seen[lower] = name
		names = append(names, name)
	}
	sort.Strings(names) // byte order, not enumeration order
	for _, name := range names {
		rec.Mods = append(rec.Mods, Mod{FileName: name, From: "jars"})
	}
	return nil
}

// dirExists reports whether path exists and is a directory.
func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
