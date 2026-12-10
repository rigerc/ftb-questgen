package verify

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "regenerate the verify goldens")

// TestVerifyGoldenJSON pins the --json report shape for the clean and the
// anomaly-carrying payloads (golden drift visible, like balance's).
// Regenerate with `go test ./internal/verify -update`.
func TestVerifyGoldenJSON(t *testing.T) {
	disk := fixtureBook(t)
	for _, name := range []string{"clean", "reid"} {
		t.Run(name, func(t *testing.T) {
			live := payload(t, name+".json")
			rep := Reconcile(disk, live)
			got, err := json.MarshalIndent(rep, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			golden := filepath.Join("..", "..", "testdata", "golden", "verify", name+".json")
			if *update {
				if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("golden: %v (run go test ./internal/verify -update)", err)
			}
			if string(want) != string(got) {
				t.Errorf("verify %s report drifted from the golden\n--- want\n%s\n--- got\n%s", name, want, got)
			}
		})
	}
}
