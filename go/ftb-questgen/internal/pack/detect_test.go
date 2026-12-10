package pack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixture returns the path of a testdata/pack fixture. Tests run in this
// package's directory, so the repo's go/ftb-questgen/testdata is two
// directories up.
func fixture(t *testing.T, parts ...string) string {
	t.Helper()
	rel := append([]string{"testdata", "pack"}, parts...)
	return filepath.Join(append([]string{"..", ".."}, rel...)...)
}

// readFixture reads a committed fixture file for a test.
func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return data
}

// TestDetectPrismRoot: a Prism root is claimed via the mmc-pack.json
// content peek, not the filename (ftb-ques-9x9).
func TestDetectPrismRoot(t *testing.T) {
	root := fixture(t, "detect", "prism")
	det, err := Detect(root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if det.Source != SourcePrism {
		t.Errorf("source = %q, want %q", det.Source, SourcePrism)
	}
	if det.Root != root {
		t.Errorf("root = %q, want %q", det.Root, root)
	}
	if filepath.Base(det.ManifestPath) != "mmc-pack.json" {
		t.Errorf("manifest path = %q, want mmc-pack.json", det.ManifestPath)
	}
}

// TestDetectCurseForgeInstanceRoot: minecraftinstance.json claims as
// CurseForge instance metadata (ftb-ques-9x9).
func TestDetectCurseForgeInstanceRoot(t *testing.T) {
	det, err := Detect(fixture(t, "detect", "cf-instance"))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if det.Source != SourceCurseForgeInstance {
		t.Errorf("source = %q, want %q", det.Source, SourceCurseForgeInstance)
	}
}

// TestDetectCurseForgeManifestRoot: a bare manifest.json with
// manifestType "minecraftModpack" claims as a CurseForge export
// (ftb-ques-9x9).
func TestDetectCurseForgeManifestRoot(t *testing.T) {
	det, err := Detect(fixture(t, "detect", "cf-manifest"))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if det.Source != SourceCurseForgeManifest {
		t.Errorf("source = %q, want %q", det.Source, SourceCurseForgeManifest)
	}
}

// TestDetectPrismWinsOverCurseForge: when Prism and CurseForge manifests
// are visible in one root, the documented priority rule makes Prism win
// and records the losing CurseForge claims (ftb-ques-9x9).
func TestDetectPrismWinsOverCurseForge(t *testing.T) {
	root := fixture(t, "detect", "prism-and-cf")
	det, err := Detect(root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if det.Source != SourcePrism {
		t.Errorf("source = %q, want %q (priority: %s)", det.Source, SourcePrism, sourcePriority)
	}
	if filepath.Base(det.ManifestPath) != "mmc-pack.json" {
		t.Errorf("manifest path = %q, want mmc-pack.json", det.ManifestPath)
	}
	seen := map[string]string{}
	for _, r := range det.Rejected {
		seen[filepath.Base(r.Path)] = r.Reason
	}
	for _, name := range []string{"manifest.json", "minecraftinstance.json"} {
		reason, ok := seen[name]
		if !ok {
			t.Errorf("rejected %s not recorded; rejections = %v", name, det.Rejected)
			continue
		}
		if !strings.Contains(reason, "priority") {
			t.Errorf("rejected %s reason = %q, want a priority note", name, reason)
		}
	}
}

// TestDetectWrongManifestTypeNotClaimed: a manifest.json whose
// manifestType is not "minecraftModpack" must not claim as CurseForge
// (ftb-ques-9x9).
func TestDetectWrongManifestTypeNotClaimed(t *testing.T) {
	root := fixture(t, "detect", "wrong-type")
	det, err := Detect(root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if det.Source != SourceUnknown {
		t.Errorf("source = %q, want %q: wrong manifestType claimed", det.Source, SourceUnknown)
	}
	if len(det.Rejected) != 1 || filepath.Base(det.Rejected[0].Path) != "manifest.json" {
		t.Errorf("rejections = %v, want exactly the manifest.json probe", det.Rejected)
	}
	if !strings.Contains(det.Rejected[0].Reason, "minecraftModpack") {
		t.Errorf("rejection reason = %q, want it to name the expected manifestType", det.Rejected[0].Reason)
	}
}

// TestDetectNeverClaimsFromFilenameAlone: three manifests with the right
// names but wrong content claim nothing (ftb-ques-9x9).
func TestDetectNeverClaimsFromFilenameAlone(t *testing.T) {
	root := fixture(t, "detect", "junk-manifests")
	det, err := Detect(root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if det.Source != SourceUnknown {
		t.Errorf("source = %q, want %q: filename must not claim", det.Source, SourceUnknown)
	}
	if len(det.Rejected) != 3 {
		t.Errorf("rejections = %d entries, want 3 (one per probed manifest)", len(det.Rejected))
	}
}

// TestDetectWalksUpToPackRoot: probing a child directory (.minecraft of a
// Prism instance) resolves the pack root above it (resolveRoot style).
func TestDetectWalksUpToPackRoot(t *testing.T) {
	child := fixture(t, "detect", "prism-child", ".minecraft")
	root := fixture(t, "detect", "prism-child")
	det, err := Detect(child)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if det.Source != SourcePrism {
		t.Errorf("source = %q, want %q", det.Source, SourcePrism)
	}
	if det.Root != root {
		t.Errorf("root = %q, want the instance root %q", det.Root, root)
	}
}

// TestDetectMissingDir: a probed path that does not exist is an error.
func TestDetectMissingDir(t *testing.T) {
	if _, err := Detect(filepath.Join("testdata", "pack", "does-not-exist")); err == nil {
		t.Fatal("Detect of a missing directory returned no error")
	}
}

// TestPeekTruncatedManifestStillClaims: the peek finds the identifying
// field even in a truncated manifest — that is what makes "detected but
// unreadable" reachable in Scan (no silent success).
func TestPeekTruncatedManifestStillClaims(t *testing.T) {
	if !peekIsArray(readFixture(t, fixture(t, "scan", "mmc-unreadable", "mmc-pack.json")), "components") {
		t.Error("truncated mmc-pack.json: components array not claimed by peek")
	}
	if got, ok := peekString(readFixture(t, fixture(t, "scan", "cf-unreadable", "manifest.json")), "manifestType", "minecraftModpack"); !ok {
		t.Errorf("truncated manifest.json: manifestType %q not claimed by peek", got)
	}
}
