package balance

import (
	"os"
	"path/filepath"
	"testing"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/emit"
	"ftb-questgen/internal/rewardpolicy"
	"ftb-questgen/internal/spec"
	"ftb-questgen/internal/style"
)

// TestRewardScaleSymmetry is the rewards-epic 4vq.6 acceptance: the SAME
// spec generates (build-time reward scaling is the generator's own
// post-pass, rewardpolicy.ApplyScale) and balances against the SAME curve
// at each `--reward` scale. One policy type, shared: the scaled book is
// clean under a policy whose scale matches, and drifts visibly under a
// policy whose scale does not.
//
// The spec is the curve itself: every quest carries exactly the fallback
// XP the generator would write at that chapter index
// (base + perChapter × chapterIndex, the internal/rewardpolicy curve).
func TestRewardScaleSymmetry(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "specs", "reward_curve.json"))
	if err != nil {
		t.Fatal(err)
	}

	for _, scale := range []struct {
		name string
		mult float64
	}{{"lean", rewardpolicy.ScaleLeanMult}, {"standard", rewardpolicy.ScaleStandardMult}, {"generous", rewardpolicy.ScaleGenerousMult}} {
		t.Run(scale.name, func(t *testing.T) {
			// A fresh decode per scale: the spec on disk is never mutated.
			sp, err := spec.Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			if errs := spec.Validate(sp); len(errs) > 0 {
				t.Fatalf("spec invalid: %v", errs)
			}
			if err := rewardpolicy.ApplyScale(sp, scale.mult); err != nil {
				t.Fatal(err)
			}
			out := t.TempDir()
			if _, err := emit.Build(sp, emit.Options{Module: 0x70, Style: style.StyleLang, Locale: "en_us", Dir: out}); err != nil {
				t.Fatalf("build at %s: %v", scale.name, err)
			}
			b, err := bookLoad(out)
			if err != nil {
				t.Fatal(err)
			}

			// The matching policy reads clean.
			p := rewardpolicy.Default()
			p.Scale = scale.mult
			rep := Analyze(b, p)
			if len(rep.Flags) != 0 {
				t.Fatalf("book built at %s, balanced with matching scale: flags = %v, want zero", scale.name, flagKinds(rep))
			}

			// The scaled xp amounts moved with the scale (lean floors at 1;
			// the curve halved/doubled as documented in PLAN §8).
			ch0 := rep.Chapters[0]
			wantXP := int64(float64(50) * scale.mult)
			if wantXP < 1 {
				wantXP = 1
			}
			if ch0.XP[0] != wantXP {
				t.Errorf("lean curve xp = %d, want %d", ch0.XP[0], wantXP)
			}
			// Item counts scaled too, floored at 1.
			wantIron := int64(float64(4) * scale.mult)
			if wantIron < 1 {
				wantIron = 1
			}
			if len(ch0.Items) == 0 || ch0.Items[0].Count != wantIron {
				t.Errorf("scaled iron count = %v, want %d", ch0.Items, wantIron)
			}
		})
	}

	// The drift case: a lean book read against a generous policy says so —
	// the curve (× scale 2) is far above what the book pays, per chapter.
	sp, err := spec.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := rewardpolicy.ApplyScale(sp, rewardpolicy.ScaleLeanMult); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if _, err := emit.Build(sp, emit.Options{Module: 0x70, Style: style.StyleLang, Locale: "en_us", Dir: out}); err != nil {
		t.Fatal(err)
	}
	b, err := bookLoad(out)
	if err != nil {
		t.Fatal(err)
	}
	p := rewardpolicy.Default()
	p.Scale = rewardpolicy.ScaleGenerousMult
	rep := Analyze(b, p)
	if len(rep.Flags) != 2 || rep.Flags[0].Kind != FlagXPCurve || rep.Flags[1].Kind != FlagXPCurve {
		t.Fatalf("lean book vs generous policy flags = %v, want two xp curve flags", flagKinds(rep))
	}
}

func bookLoad(dir string) (*book.Book, error) { return book.Load(dir) }
