package modindex

import (
	"errors"
	"strings"

	"ftb-questgen/internal/pack"
)

// PackReader adapts this package's TOML knowledge to pack.IndexReader, so
// pack.Scan reads per-mod metadata with the real parser instead of a test
// stub: PackReader().DirName() is ".index" (the Prism convention) and
// ReadFile parses one file with the same parseEntry Load uses, so the field
// checklist and the type-checking error model are identical to Load's.
//
// Dependency direction (load-bearing): this package imports internal/pack;
// pack never imports this package — it defines the IndexReader interface
// and owns the directory walking and degradation policy, the reader owns
// one file. The adapter lives here, on the reader side, so the scan layer
// stays reader-agnostic and import-cycle-free.
//
// Contract mapping:
//
//   - Layout: DirName is ".index", so pack walks <mods>/.index/*.toml —
//     the Prism instance layout (LayoutPrismIndex). Packwiz pack roots keep
//     their per-mod .toml files directly in mods/ (LayoutPackwizMods);
//     scanning such a pack with this reader needs pack.WithIndexDir("."),
//     because the default walk would find no .index and degrade silently
//     to jar filenames, skipping the metadata entirely.
//   - Errors are per-file: TOML syntax errors, a known field of the wrong
//     type, and an incomplete [update.X] table come back as ReadFile
//     errors; pack records each as a warning naming the file and keeps
//     scanning the rest — the same entries Load collects in Index.Errors.
//   - "Not a mod entry" maps to pack's empty-FileName skip convention (an
//     empty Mod with no error, skipped without a warning) in two cases: a
//     file whose name does not end in .toml (jars and anything else are
//     not metadata, exactly as in Load), and a file that parses but
//     carries no filename key (errNoFilename). The latter deliberately
//     differs from Load, which reports it as a per-file error; see
//     errNoFilename for why both decisions are right.
//   - Knowledge survives into the run record: filename, name and side map
//     directly; the x-prismlauncher-* fields (loaders, mc versions,
//     release type) and the [download] table map onto the pack.Mod fields
//     added for this adapter; [update.curseforge] ids fill Mod.ProjectID/
//     FileID — the fields the other pack sources already use — and
//     [update.modrinth] maps onto Mod.Modrinth. Nothing an Entry carries
//     is dropped between the reader and the record; fields stay zero when
//     the TOML does not carry them.
func PackReader() pack.IndexReader { return packReader{} }

type packReader struct{}

func (packReader) DirName() string { return ".index" }

func (packReader) ReadFile(name string, data []byte) (pack.Mod, error) {
	if !strings.HasSuffix(name, ".toml") {
		return pack.Mod{}, nil // jars and anything else are not metadata
	}
	entry, err := parseEntry(name, data)
	if errors.Is(err, errNoFilename) {
		return pack.Mod{}, nil // parses, names no mod file: not a mod entry
	}
	if err != nil {
		return pack.Mod{}, err
	}
	mod := pack.Mod{
		FileName:    entry.Filename,
		Name:        entry.Name,
		Side:        entry.Side,
		Loaders:     entry.Loaders,
		MCVersions:  entry.MCVersions,
		ReleaseType: entry.ReleaseType,
		Download: pack.Download{
			HashFormat: entry.Download.HashFormat,
			Hash:       entry.Download.Hash,
			URL:        entry.Download.URL,
		},
	}
	if entry.Modrinth != nil {
		mod.Modrinth = &pack.Modrinth{ModID: entry.Modrinth.ModID, Version: entry.Modrinth.Version}
	}
	if entry.CurseForge != nil {
		mod.ProjectID = entry.CurseForge.ProjectID
		mod.FileID = entry.CurseForge.FileID
	}
	return mod, nil
}
