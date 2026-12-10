package pack

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// Manifest is the strict (whole-file) read of the manifest that claimed the
// pack. Fields a format does not carry stay at their zero value; unknown
// fields are ignored (plain encoding/json), because real manifests carry
// far more than this package reads.
type Manifest struct {
	// Source is the format the manifest was read as.
	Source Source
	// Path is the manifest file, joined from the detected root.
	Path string
	// Name is the pack name, when the format (or instance.cfg) carries one.
	Name string
	// GameVersion is the Minecraft version, when present.
	GameVersion string
	// Loader is a best-effort "loader version" string, e.g. "Forge 47.3.0";
	// empty when the format does not carry one.
	Loader string
	// Components are the Prism mmc-pack.json components (uid + version),
	// sorted by uid byte order. Nil for other formats.
	Components []Component
}

// Component is one entry of Prism's mmc-pack.json "components" array.
type Component struct {
	UID     string
	Version string
}

// mmcComponent is the on-disk shape of one mmc-pack.json component.
type mmcComponent struct {
	UID     string `json:"uid"`
	Version string `json:"version"`
}

// Download carries the [download] table of per-mod TOML metadata
// (an IndexReader, i.e. internal/modindex's PackReader). Zero for the
// other sources.
type Download struct {
	HashFormat string
	Hash       string
	URL        string
}

// Modrinth is the [update.modrinth] table of per-mod TOML metadata; nil
// when the source carries none.
type Modrinth struct {
	ModID   string
	Version string
}

// Mod is one mod entry in a scan run record (scan.go).
type Mod struct {
	// FileName is the mod file name as it appears on disk (jar listing,
	// metadata reader) or as named by the pack metadata. Empty when the
	// source carries only CurseForge ids (a manifest.json export names
	// files by projectID/fileID, not by name).
	FileName string
	// Name is a display name, when the source carries one.
	Name string
	// ProjectID and FileID are CurseForge ids; 0 when the source has none.
	// For index-reader entries they come from the TOML's
	// [update.curseforge] table.
	ProjectID int64
	FileID    int64
	// Required is set on CurseForge manifest entries that are marked
	// required; zero everywhere else.
	Required bool
	// From names where this entry came from: the detected source
	// ("prism", "curseforge-instance", "curseforge-manifest"), "index"
	// (an IndexReader), or "jars" (the fallback filename listing).
	From string
	// The fields below are carried from per-mod TOML metadata (an
	// IndexReader — internal/modindex's PackReader) and stay zero for the
	// other sources (jar listing, CurseForge manifests): the packwiz /
	// Prism .index entry knowledge, so a scan record drops nothing the
	// reader parsed.
	Side string // "client", "server", "both", or "" when absent
	// Loaders and MCVersions are the x-prismlauncher-loaders and
	// x-prismlauncher-mc-versions lists; nil when absent.
	Loaders     []string
	MCVersions  []string
	ReleaseType string // x-prismlauncher-release-type
	// Download is the TOML [download] table.
	Download Download
	// Modrinth is the TOML [update.modrinth] table; nil when absent.
	Modrinth *Modrinth
}

// readManifest strictly parses the claimed manifest file with
// encoding/json and returns its metadata plus the mod entries it names.
// Unlike the peek (peek.go), this must succeed: a manifest that was
// detected but cannot be read is an error, never a silently empty result.
func readManifest(source Source, path string, data []byte) (*Manifest, []Mod, error) {
	man := &Manifest{Source: source, Path: path}
	var mods []Mod
	switch source {
	case SourcePrism:
		var doc struct {
			FormatVersion int            `json:"formatVersion"`
			Components    []mmcComponent `json:"components"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			return nil, nil, unreadableErr(path, err)
		}
		// mmc-pack.json carries no pack name; instance.cfg is read
		// separately by Scan.
		comps := make([]Component, 0, len(doc.Components))
		for _, c := range doc.Components {
			comps = append(comps, Component{UID: c.UID, Version: c.Version})
		}
		sort.Slice(comps, func(i, j int) bool { return comps[i].UID < comps[j].UID })
		man.Components = comps
		for _, c := range comps {
			switch c.UID {
			case "net.minecraft":
				man.GameVersion = c.Version
			case "net.minecraftforge":
				man.Loader = "Forge " + c.Version
			case "net.neoforged":
				man.Loader = "NeoForge " + c.Version
			}
		}
		// Prism components describe the loader stack, not individual mods;
		// mod entries come from the metadata dir or the jar listing.
	case SourceCurseForgeInstance:
		var doc struct {
			Name          string `json:"name"`
			GameVersion   string `json:"gameVersion"`
			BaseModLoader *struct {
				Name               string `json:"name"`
				MinecraftVersion   string `json:"minecraftVersion"`
				MavenVersionString string `json:"mavenVersionString"`
				Version            string `json:"version"`
			} `json:"baseModLoader"`
			InstalledAddons []struct {
				AddonID  int64  `json:"addonID"`
				FileID   int64  `json:"fileID"`
				Name     string `json:"name"`
				FileName string `json:"fileName"`
			} `json:"installedAddons"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			return nil, nil, unreadableErr(path, err)
		}
		man.Name = doc.Name
		man.GameVersion = doc.GameVersion
		if doc.BaseModLoader != nil {
			ver := doc.BaseModLoader.MavenVersionString
			if ver == "" {
				ver = doc.BaseModLoader.Version
			}
			man.Loader = strings.TrimSpace(doc.BaseModLoader.Name + " " + ver)
		}
		for _, a := range doc.InstalledAddons {
			mods = append(mods, Mod{
				FileName:  a.FileName,
				Name:      a.Name,
				ProjectID: a.AddonID,
				FileID:    a.FileID,
				From:      string(source),
			})
		}
	case SourceCurseForgeManifest:
		var doc struct {
			ManifestType    string `json:"manifestType"`
			ManifestVersion int    `json:"manifestVersion"`
			Name            string `json:"name"`
			ProjectID       int64  `json:"projectID"`
			McVersion       string `json:"mcVersion"`
			Files           []struct {
				ProjectID int64 `json:"projectID"`
				FileID    int64 `json:"fileID"`
				Required  bool  `json:"required"`
			} `json:"files"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			return nil, nil, unreadableErr(path, err)
		}
		man.Name = doc.Name
		man.GameVersion = doc.McVersion
		// An export names its mods by CurseForge id only; filenames are
		// unknown until the files are downloaded.
		for _, f := range doc.Files {
			mods = append(mods, Mod{
				ProjectID: f.ProjectID,
				FileID:    f.FileID,
				Required:  f.Required,
				From:      string(source),
			})
		}
	default:
		return nil, nil, fmt.Errorf("pack: %s: no manifest reader for source %q", path, source)
	}
	sortMods(mods)
	return man, mods, nil
}

// unreadableErr frames a strict-read failure as the "detected but
// unreadable" error the degradation contract requires.
func unreadableErr(path string, err error) error {
	return fmt.Errorf("pack: detected manifest %s is unreadable: %w", path, err)
}

// readInstanceCfg reads the one field Scan cares about from a Prism
// instance.cfg (Java properties, `key=value` per line): the instance name.
// This is optional metadata: when absent, Scan degrades silently; when
// unreadable, Scan records a warning naming the file. No full properties
// parser — escapes and multiline values are out of scope for a name.
func readInstanceCfg(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "name=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "name=")), nil
		}
	}
	return "", sc.Err()
}

// sortMods orders mod entries deterministically: by source, then file name,
// then display name, then ids — all byte order, never enumeration order.
func sortMods(mods []Mod) {
	sort.Slice(mods, func(i, j int) bool {
		a, b := mods[i], mods[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.FileName != b.FileName {
			return a.FileName < b.FileName
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.ProjectID != b.ProjectID {
			return a.ProjectID < b.ProjectID
		}
		return a.FileID < b.FileID
	})
}
