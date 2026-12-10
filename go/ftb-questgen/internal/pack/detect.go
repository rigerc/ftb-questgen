package pack

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// Source names the launcher or pack format that claimed a directory.
type Source string

const (
	// SourceUnknown means no manifest claimed the directory. Detection never
	// claims a format from a filename alone (see sourcePriority).
	SourceUnknown Source = "unknown"
	// SourcePrism: a Prism Launcher / MultiMC instance, identified by
	// mmc-pack.json.
	SourcePrism Source = "prism"
	// SourceCurseForgeInstance: CurseForge app instance metadata
	// (minecraftinstance.json).
	SourceCurseForgeInstance Source = "curseforge-instance"
	// SourceCurseForgeManifest: a CurseForge modpack export (manifest.json).
	SourceCurseForgeManifest Source = "curseforge-manifest"
)

// sourcePriority is the documented rule for which format claims a pack root
// when several manifests are visible at or above it:
//
//  1. Prism    mmc-pack.json        (SourcePrism)
//  2. CurseForge minecraftinstance.json (SourceCurseForgeInstance)
//  3. CurseForge manifest.json      (SourceCurseForgeManifest)
//
// Rationale: a Prism instance keeps its authoritative component list in
// mmc-pack.json even when someone copied a CurseForge export
// (manifest.json) or the CurseForge app's instance metadata
// (minecraftinstance.json) into the same directory, so Prism wins. Within
// CurseForge, minecraftinstance.json (what the app actually has installed)
// outranks manifest.json (what an export promised, possibly stale).
//
// Claiming is always peek-before-claim: a format claims a root only when
// the manifest's identifying field is present in the *content* — mmc-pack
// needs a top-level `components` array, minecraftinstance.json needs
// `installedAddons` or `baseModLoader`, and manifest.json needs
// `manifestType == "minecraftModpack"`. A filename alone never claims
// anything.
const sourcePriority = "mmc-pack.json > minecraftinstance.json > manifest.json"

// Detection is the result of probing a directory (and its ancestors) for a
// pack manifest.
type Detection struct {
	// Source is the format that claimed the pack; SourceUnknown when none
	// did.
	Source Source
	// Root is the directory whose manifest claimed the pack. Detect walks
	// upward (resolveRoot style), so this can be an ancestor of the probed
	// directory. When nothing claims, Root is the probed directory itself.
	Root string
	// ManifestPath is the manifest file that made the claim, joined from
	// Root. Empty when Source is SourceUnknown.
	ManifestPath string
	// Rejected lists the candidate manifests in the claiming root that were
	// probed and did not claim, including claims that lost the
	// source-priority selection. Nothing is recorded for directories that
	// did not claim (only the winning root's candidates are diagnostics).
	// Sorted by path, byte order.
	Rejected []Rejected
}

// Rejected is a candidate manifest that did not claim the pack.
type Rejected struct {
	Path   string
	Reason string
}

// candidate is one known manifest filename and its content probe.
type candidate struct {
	name   string // manifest filename inside a pack root
	source Source
	// peek applies the format's identifying-field probe to the file
	// content. It returns a rejection reason when the file does not claim.
	peek func(data []byte) (reason string, claimed bool)
}

// candidates is the probe table in source-priority order (sourcePriority).
var candidates = []candidate{
	{
		name:   "mmc-pack.json",
		source: SourcePrism,
		peek: func(data []byte) (string, bool) {
			// Identifying field: a top-level `components` array.
			if peekIsArray(data, "components") {
				return "", true
			}
			return "no top-level \"components\" array", false
		},
	},
	{
		name:   "minecraftinstance.json",
		source: SourceCurseForgeInstance,
		peek: func(data []byte) (string, bool) {
			// Identifying fields: `installedAddons` array or
			// `baseModLoader` object, the two structures that carry the
			// installed mod list and loader state.
			switch {
			case peekIsArray(data, "installedAddons"):
				return "", true
			case peekIsObject(data, "baseModLoader"):
				return "", true
			default:
				return "neither \"installedAddons\" nor \"baseModLoader\" present", false
			}
		},
	},
	{
		name:   "manifest.json",
		source: SourceCurseForgeManifest,
		peek: func(data []byte) (string, bool) {
			// Identifying field: manifestType == "minecraftModpack". Other
			// manifestType values (and a missing field) do not claim: this
			// is the wrong-type fixture case.
			got, ok := peekString(data, "manifestType", "minecraftModpack")
			if ok {
				return "", true
			}
			if got == "" {
				return "no \"manifestType\" string", false
			}
			return fmt.Sprintf("manifestType %q, want \"minecraftModpack\"", got), false
		},
	},
}

// Detect identifies the pack source from a directory, resolveRoot style: it
// probes the directory with the candidate table (in source-priority order),
// and when nothing there claims, walks to the parent directory, repeating
// until the filesystem root. The first directory whose manifest claims wins
// and becomes Detection.Root.
//
// Every probe is a content peek (peek.go): a manifest claims its format
// only when the identifying field is present in the bytes, so a
// manifest.json of the wrong manifestType, a truncated manifest, or a file that
// merely bears the right name is never claimed. The probe is lenient about
// damage *after* the identifying field — such a manifest claims, and the
// strict read in Scan then turns it into a "detected but unreadable" error
// rather than a silent no-op.
//
// When nothing claims anywhere, Detect returns a Detection with
// SourceUnknown and no error: "this is not a pack" is a valid answer for
// detect. Scan decides whether that is acceptable (it is, with a warning).
func Detect(dir string) (Detection, error) {
	start := filepath.Clean(dir)
	info, err := os.Stat(start)
	if err != nil {
		return Detection{}, fmt.Errorf("pack: probe %s: %w", start, err)
	}
	if !info.IsDir() {
		return Detection{}, fmt.Errorf("pack: probe %s: not a directory", start)
	}
	var startRejections []Rejected
	for dir := start; ; {
		det, ok := detectDir(dir)
		if ok {
			det.Root = dir
			return det, nil
		}
		if dir == start {
			// Keep the start directory's probe diagnostics: when nothing
			// claims anywhere, the caller still wants to know why the
			// manifests it pointed at were rejected.
			startRejections = det.Rejected
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break // filesystem root reached
		}
		dir = parent
	}
	return Detection{Source: SourceUnknown, Root: start, Rejected: startRejections}, nil
}

// detectDir probes one directory with the candidate table and reports
// whether it claimed a format. Candidates are evaluated in source-priority
// order; when more than one claims, the higher-priority claim wins and the
// losers are recorded in Detection.Rejected.
func detectDir(dir string) (Detection, bool) {
	var det Detection
	type claim struct {
		cand candidate
		path string
	}
	var claims []claim
	for _, cand := range candidates {
		path := filepath.Join(dir, cand.name)
		data, err := os.ReadFile(path)
		if err != nil {
			// Absent is normal; only record a real read failure.
			if !errors.Is(err, fs.ErrNotExist) {
				det.Rejected = append(det.Rejected, Rejected{
					Path:   path,
					Reason: fmt.Sprintf("unreadable: %v", err),
				})
			}
			continue
		}
		reason, claimed := cand.peek(data)
		if claimed {
			claims = append(claims, claim{cand: cand, path: path})
			continue
		}
		det.Rejected = append(det.Rejected, Rejected{
			Path:   path,
			Reason: "not claimed: " + reason,
		})
	}
	if len(claims) == 0 {
		sortRejected(det.Rejected)
		return det, false
	}
	// claims is in candidate order, which is source-priority order, so the
	// first claim is the winner regardless of filesystem enumeration order.
	winner := claims[0]
	det.Source = winner.cand.source
	det.ManifestPath = winner.path
	for _, c := range claims[1:] {
		det.Rejected = append(det.Rejected, Rejected{
			Path:   c.path,
			Reason: fmt.Sprintf("claim present but %s has higher priority (%s)", winner.cand.name, sourcePriority),
		})
	}
	sortRejected(det.Rejected)
	return det, true
}

// sortRejected orders rejections by path, byte order (determinism rule:
// no filesystem-enumeration order in output).
func sortRejected(rs []Rejected) {
	sort.Slice(rs, func(i, j int) bool { return rs[i].Path < rs[j].Path })
}
