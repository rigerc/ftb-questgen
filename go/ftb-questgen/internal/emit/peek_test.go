package emit

import (
	"os"
	"testing"

	"ftb-questgen/internal/style"
)

// TestPeekBuiltBook writes the built books into os.TempDir() so a human can
// inspect the emitted shape. Enabled only with FTBQ_PEEK=1:
//
//	FTBQ_PEEK=1 go test -run TestPeekBuiltBook -v ./internal/emit
func TestPeekBuiltBook(t *testing.T) {
	if os.Getenv("FTBQ_PEEK") == "" {
		t.Skip("enable with FTBQ_PEEK=1")
	}
	dir, err := os.MkdirTemp("", "ftb-questgen-peek-*")
	if err != nil {
		t.Fatal(err)
	}
	buildSpec(t, dir, Options{Style: style.StyleLang, Dir: dir})
	t.Logf("lang book written to %s", dir)
	dir2, err := os.MkdirTemp("", "ftb-questgen-peek-*")
	if err != nil {
		t.Fatal(err)
	}
	buildSpec(t, dir2, Options{Style: style.StyleInline, Dir: dir2})
	t.Logf("inline book written to %s", dir2)
}
