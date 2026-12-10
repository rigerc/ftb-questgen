// Package modindex reads packwiz-format mod metadata into typed knowledge:
// the entries under a packwiz pack root's mods/ directory, and Prism
// launcher instances, whose mods/.index/*.toml files use the same format
// (adopted from GoMCTools internal/modpack/pack.go: one packwiz reader
// covers both). The knowledge store consumes Entry; nothing here re-emits
// TOML or talks to the network.
//
// # The field checklist
//
// Each Entry carries exactly what the knowledge store needs (the checklist
// from GoMCTools' indexFile struct, §5.1 of QUESTLINE-PLAN.md):
//
//   - filename, name, side — the core packwiz entry fields
//   - x-prismlauncher-loaders, x-prismlauncher-mc-versions,
//     x-prismlauncher-release-type — Prism's annotations, read as string
//     lists (a lone string is accepted as a one-element list)
//   - download.hash, download.hash-format, download.url
//   - [update.modrinth] (mod-id, version) and [update.curseforge]
//     (project-id, file-id) — kept as INT64 values; a display string like
//     "project 1 file 2" is formatted only at the UI/JSON layer, never
//     stored, so knowledge consumers never re-parse ids
//
// # Unknown TOML keys: ignored, deliberately
//
// Keys outside the checklist — including packwiz's own download.mode, which
// is real-world metadata this reader has no use for — are dropped. The
// decision is deliberate: this package produces knowledge for a store that
// never re-emits TOML, so preserved unknowns would be dead weight carried
// through every pipeline stage. If a future consumer needs a field, the fix
// is to add it to Entry (and to this checklist), not to keep a raw passthrough.
// Ignoring unknowns is bounded by type-checking the known ones: a *known*
// field with the wrong value type is an entry error, never silently skipped.
//
// # Error model: no silent success
//
// Load never aborts the walk on one bad file (the GoMCTools anti-pattern),
// but a detected .toml entry that cannot yield valid knowledge is surfaced
// as an error on that entry, never dropped:
//
//   - Structural errors (root has no mods/ directory, directory unreadable)
//     come back as Load's error.
//   - Per-file problems (unreadable file, TOML syntax, a known field of the
//     wrong type, a missing filename, an [update.X] table missing its ids)
//     are collected in Index.Errors while the remaining files still load.
//     Index.Err() folds them into one error for reporting.
//
// An empty directory is a valid, empty Index — the caller decides whether
// that is a problem.
//
// # Determinism
//
// Entries and Errors are sorted by their source file path in raw byte
// order, so output never depends on ReadDir order, locale, or OS.
//
// Paths are filepath-joined throughout, directories are not recursed into
// (Prism's .index is flat), and symlinked entries are skipped, never
// followed: the portability contract forbids symlink chasing (PLAN §4).
package modindex

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ftb-questgen/internal/toml"
)

// Layout names the directory layout Load found.
type Layout uint8

const (
	// LayoutEmpty is never returned: a root without mods/ is an error.
	// The zero value is reserved so mistakes are obvious.
	LayoutEmpty Layout = iota
	// LayoutPrismIndex: <root>/mods/.index/*.toml (Prism launcher).
	LayoutPrismIndex
	// LayoutPackwizMods: <root>/mods/*.toml (packwiz pack root). Used when
	// no .index directory exists; if both exist, .index wins (Prism's own
	// metadata is authoritative for an instance).
	LayoutPackwizMods
)

func (l Layout) String() string {
	switch l {
	case LayoutPrismIndex:
		return "prism-index"
	case LayoutPackwizMods:
		return "packwiz-mods"
	}
	return "empty"
}

// Modrinth is the [update.modrinth] table. Both fields are required when
// the table is present.
type Modrinth struct {
	ModID   string
	Version string
}

// CurseForge is the [update.curseforge] table. Both ids are required ints
// when the table is present; format display strings only at the UI/JSON
// layer, never store them here.
type CurseForge struct {
	ProjectID int64
	FileID    int64
}

// Download is the [download] table's fields the knowledge store needs.
type Download struct {
	HashFormat string
	Hash       string
	URL        string
}

// Entry is the knowledge carried by one mod metadata TOML file. File is the
// source path relative to the Load root; Filename is the `filename` key
// (the jar's name). All optional fields stay zero when absent.
type Entry struct {
	File        string
	Filename    string
	Name        string
	Side        string   // "client", "server", "both", or "" when absent
	Loaders     []string // x-prismlauncher-loaders
	MCVersions  []string // x-prismlauncher-mc-versions
	ReleaseType string   // x-prismlauncher-release-type
	Download    Download
	Modrinth    *Modrinth   // nil unless [update.modrinth] is present
	CurseForge  *CurseForge // nil unless [update.curseforge] is present
}

// FileError is one detected-but-unreadable entry: the source file plus what
// went wrong. It is never silently dropped from a walk.
type FileError struct {
	File string // path relative to the Load root
	Err  error
}

func (e FileError) Error() string {
	return fmt.Sprintf("modindex: %s: %v", e.File, e.Err)
}

func (e FileError) Unwrap() error { return e.Err }

// Index is the result of loading a pack root or instance.
type Index struct {
	Layout  Layout
	Entries []Entry // sorted by File in raw byte order
	Errors  []FileError
}

// Err folds the per-file errors into one error, or returns nil when every
// detected entry loaded. The result is deterministic: errors in file order.
func (ix *Index) Err() error {
	if len(ix.Errors) == 0 {
		return nil
	}
	errs := make([]error, len(ix.Errors))
	for i, fe := range ix.Errors {
		errs[i] = fe
	}
	return errors.Join(errs...)
}

// Load walks the mod metadata of a packwiz pack root or Prism instance at
// root and returns the parsed knowledge. See the package comment for the
// error model and the unknown-keys decision.
func Load(root string) (*Index, error) {
	mods := filepath.Join(root, "mods")
	indexDir := filepath.Join(mods, ".index")

	dir, layout := "", LayoutEmpty
	if isDir(indexDir) {
		dir, layout = indexDir, LayoutPrismIndex
	} else if isDir(mods) {
		dir, layout = mods, LayoutPackwizMods
	} else {
		return nil, fmt.Errorf("modindex: %s: no mods directory (looked for %s and %s)", root, indexDir, mods)
	}

	names, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("modindex: %s: %w", dir, err)
	}

	ix := &Index{Layout: layout}
	for _, name := range names {
		if name.IsDir() || name.Type()&fs.ModeSymlink != 0 {
			continue // .index is flat; symlinks are never followed (PLAN §4)
		}
		if !strings.HasSuffix(name.Name(), ".toml") {
			continue // jars and anything else are not metadata
		}
		full := filepath.Join(dir, name.Name())
		rel := relToRoot(root, full)
		data, err := os.ReadFile(full)
		if err != nil {
			ix.Errors = append(ix.Errors, FileError{File: rel, Err: err})
			continue
		}
		entry, perr := parseEntry(rel, data)
		if perr != nil {
			ix.Errors = append(ix.Errors, FileError{File: rel, Err: perr})
			continue
		}
		ix.Entries = append(ix.Entries, entry)
	}

	sort.SliceStable(ix.Entries, func(i, j int) bool { return ix.Entries[i].File < ix.Entries[j].File })
	sort.SliceStable(ix.Errors, func(i, j int) bool { return ix.Errors[i].File < ix.Errors[j].File })
	return ix, nil
}

// relToRoot renders full relative to root (deterministic, no absolute paths
// leaking into knowledge). Paths that escape the root keep their full form
// rather than ../.. noise.
func relToRoot(root, full string) string {
	rel, err := filepath.Rel(root, full)
	if err != nil || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
		return full
	}
	return rel
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// errNoFilename marks a file that parsed but carries no filename key: it
// names no mod file. The two consumers treat it differently, deliberately:
// Load surfaces it as a per-file error (no silent success — Load answers
// "what does this index say"), while the pack adapter (packreader.go) maps
// it to pack's empty-FileName "not a mod entry" skip (the adapter answers
// "which mods does this index list", and a TOML that names no jar is
// simply not a mod entry there).
var errNoFilename = errors.New("missing required key \"filename\"")

// parseEntry turns one metadata file into an Entry. Every known field is
// type-checked (wrong type is an error, never a silent skip); unknown keys
// are ignored (package comment). Errors quote the offending key and its
// source line where the parser recorded one.
func parseEntry(file string, data []byte) (Entry, error) {
	tbl, err := toml.Parse(data)
	if err != nil {
		return Entry{}, fmt.Errorf("parse: %w", err)
	}
	e := Entry{File: file}

	v, ok := tbl.Get("filename")
	if !ok {
		return Entry{}, errNoFilename
	}
	if v.Kind != toml.KindString {
		return Entry{}, fmt.Errorf("key \"filename\": %s, line %d: want string", v.Kind, v.Line)
	}
	e.Filename = v.Str

	if err := tableString(tbl, "name", &e.Name); err != nil {
		return Entry{}, err
	}
	if err := tableString(tbl, "side", &e.Side); err != nil {
		return Entry{}, err
	}
	if err := tableString(tbl, "x-prismlauncher-release-type", &e.ReleaseType); err != nil {
		return Entry{}, err
	}
	for _, key := range []struct {
		name string
		dst  *[]string
	}{
		{"x-prismlauncher-loaders", &e.Loaders},
		{"x-prismlauncher-mc-versions", &e.MCVersions},
	} {
		v, ok := tbl.Get(key.name)
		if !ok {
			continue
		}
		list, err := stringList(v, key.name)
		if err != nil {
			return Entry{}, err
		}
		*key.dst = list
	}

	if dl, ok := tbl.Get("download"); ok {
		t := dl.TableValue()
		if t == nil {
			return Entry{}, fmt.Errorf("key \"download\": %s, line %d: want a table", dl.Kind, dl.Line)
		}
		if err := tableString(t, "hash-format", &e.Download.HashFormat); err != nil {
			return Entry{}, err
		}
		if err := tableString(t, "hash", &e.Download.Hash); err != nil {
			return Entry{}, err
		}
		if err := tableString(t, "url", &e.Download.URL); err != nil {
			return Entry{}, err
		}
	}

	if upd, ok := tbl.Get("update"); ok {
		ut := upd.TableValue()
		if ut == nil {
			return Entry{}, fmt.Errorf("key \"update\": %s, line %d: want a table", upd.Kind, upd.Line)
		}
		if v, ok := ut.Get("modrinth"); ok {
			t := v.TableValue()
			if t == nil {
				return Entry{}, fmt.Errorf("[update.modrinth]: %s, line %d: want a table", v.Kind, v.Line)
			}
			mr := &Modrinth{}
			if err := tableString(t, "mod-id", &mr.ModID); err != nil {
				return Entry{}, err
			}
			if err := tableString(t, "version", &mr.Version); err != nil {
				return Entry{}, err
			}
			if mr.ModID == "" || mr.Version == "" {
				return Entry{}, fmt.Errorf("[update.modrinth] (line %d): both mod-id and version are required, got mod-id %q version %q", v.Line, mr.ModID, mr.Version)
			}
			e.Modrinth = mr
		}
		if v, ok := ut.Get("curseforge"); ok {
			t := v.TableValue()
			if t == nil {
				return Entry{}, fmt.Errorf("[update.curseforge]: %s, line %d: want a table", v.Kind, v.Line)
			}
			cf := &CurseForge{}
			if err := tableInt(t, "project-id", &cf.ProjectID); err != nil {
				return Entry{}, err
			}
			if err := tableInt(t, "file-id", &cf.FileID); err != nil {
				return Entry{}, err
			}
			e.CurseForge = cf
		}
	}

	return e, nil
}

// tableString copies an optional string key into dst, erroring on a present
// key of the wrong kind.
func tableString(t *toml.Table, key string, dst *string) error {
	v, ok := t.Get(key)
	if !ok {
		return nil
	}
	if v.Kind != toml.KindString {
		return fmt.Errorf("key %q: %s, line %d: want string", key, v.Kind, v.Line)
	}
	*dst = v.Str
	return nil
}

// tableInt copies an optional integer key into dst, erroring on a present
// key of the wrong kind. Ints stay ints: display strings are formatted
// elsewhere, never stored.
func tableInt(t *toml.Table, key string, dst *int64) error {
	v, ok := t.Get(key)
	if !ok {
		return nil
	}
	if v.Kind != toml.KindInteger {
		return fmt.Errorf("key %q: %s, line %d: want integer (ids are stored as ints, not strings)", key, v.Kind, v.Line)
	}
	*dst = v.Int
	return nil
}

// stringList reads a key whose value is a list of strings. A lone string is
// tolerated as a one-element list (hand-written files); anything else is an
// error.
func stringList(v *toml.Value, key string) ([]string, error) {
	switch v.Kind {
	case toml.KindString:
		return []string{v.Str}, nil
	case toml.KindArray:
		out := make([]string, 0, len(v.Array))
		for i, el := range v.Array {
			if el.Kind != toml.KindString {
				return nil, fmt.Errorf("key %q: element %d is a %s, line %d: want string", key, i, el.Kind, el.Line)
			}
			out = append(out, el.Str)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("key %q: %s, line %d: want a list of strings", key, v.Kind, v.Line)
	}
}
