package snbt

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testdataPath resolves a path relative to go/ftb-questgen/testdata/.
func testdataPath(t *testing.T, rel string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "testdata", rel))
	if err != nil {
		t.Fatalf("resolve %s: %v", rel, err)
	}
	return abs
}

func firstDiff(a, b []byte) string {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			lo := i - 40
			if lo < 0 {
				lo = 0
			}
			hi := i + 40
			if hi > len(a) {
				hi = len(a)
			}
			return fmt.Sprintf("offset %d: input %.40q / output %.40q", i, a[lo:hi], b[lo:hi])
		}
	}
	if len(a) != len(b) {
		return fmt.Sprintf("length %d vs %d (tail input %q / tail output %q)", len(a), len(b), a[n:], b[n:])
	}
	return "none"
}

func roundTripFile(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	f, err := Parse(data)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	out := f.Bytes()
	if !bytes.Equal(data, out) {
		t.Fatalf("round-trip mismatch for %s:\n  input %d bytes, output %d bytes\n  first diff: %s",
			path, len(data), len(out), firstDiff(data, out))
	}
	// Determinism: a second parse+emit cycle must be identical again.
	f2, err := Parse(out)
	if err != nil {
		t.Fatalf("reparse %s: %v", path, err)
	}
	if !bytes.Equal(out, f2.Bytes()) {
		t.Fatalf("emit not idempotent for %s", path)
	}
}

func roundTripDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.IsDir() {
			roundTripDir(t, p)
			continue
		}
		if strings.EqualFold(filepath.Ext(e.Name()), ".snbt") {
			roundTripFile(t, p)
		}
	}
}

// TestRoundTripRealChapters is the core M1 acceptance: every chapter of the
// fixture books (real CRLF and LF layouts, plus the merged-book artifacts with
// their comma quirks) must re-emit byte-identical.
func TestRoundTripRealChapters(t *testing.T) {
	for _, dir := range []string{"books/host-crlf", "books/donor", "books/merged", "books/inline"} {
		roundTripDir(t, testdataPath(t, dir))
	}
}

// TestRoundTripQbeditSamples covers the vendored qbedit round-trip samples:
// the multi-line LF chapter and the single-line inline variant (no trailing
// newline, embedded \r escapes inside strings).
func TestRoundTripQbeditSamples(t *testing.T) {
	for _, rel := range []string{"snbt/test_rt.snbt", "snbt/test_rt2.snbt"} {
		roundTripFile(t, testdataPath(t, rel))
	}
}

// TestRoundTripEdgeFiles covers the crafted edge fixture in both LF and CRLF:
// comments, escapes, unicode, number suffixes, empty containers, quoted keys,
// unquoted tokens, -/# no-id forms, trailing comma.
func TestRoundTripEdgeFiles(t *testing.T) {
	for _, rel := range []string{"snbt/edge_lf.snbt", "snbt/edge_crlf.snbt"} {
		roundTripFile(t, testdataPath(t, rel))
	}
}

// TestUnquotedLongSurvives pins the table_id case from real books.
func TestUnquotedLongSurvives(t *testing.T) {
	f, err := Parse([]byte("{\n\ttable_id: 2492709722703021786L\n}\n"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	c := f.Root.(*Compound)
	v, ok := c.Get("table_id")
	if !ok {
		t.Fatal("table_id missing")
	}
	sc := v.(*Scalar)
	if sc.Kind != KindLong {
		t.Fatalf("kind = %v, want KindLong", sc.Kind)
	}
	if got, err := sc.Int64(); err != nil || got != 2492709722703021786 {
		t.Fatalf("Int64 = %d, %v", got, err)
	}
	if got := f.Bytes(); string(got) != "{\n\ttable_id: 2492709722703021786L\n}\n" {
		t.Fatalf("emit = %q", got)
	}
}

// TestNoIDFormsTolerated pins - and #-prefixed "no id" values: read without
// error, preserved verbatim on emit.
func TestNoIDFormsTolerated(t *testing.T) {
	f, err := Parse([]byte("{\n\tid: \"-\"\n\tgroup: \"#7F\"\n}\n"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	out := f.Bytes()
	if string(out) != "{\n\tid: \"-\"\n\tgroup: \"#7F\"\n}\n" {
		t.Fatalf("emit = %q", out)
	}
}

// TestEmptyArrayWithSpace pins empty arrays written [ ] (with inner space),
// as real FTB books emit them.
func TestEmptyArrayWithSpace(t *testing.T) {
	for _, in := range []string{"{ quest_links: [ ] }", "{ quest_links: [] }"} {
		f, err := Parse([]byte(in))
		if err != nil {
			t.Fatalf("parse %q: %v", in, err)
		}
		if got := string(f.Bytes()); got != in {
			t.Fatalf("emit %q -> %q", in, got)
		}
	}
}

// TestTabIndentationPreserved pins tab indentation surviving verbatim.
func TestTabIndentationPreserved(t *testing.T) {
	in := "{\n\tquests: [\n\t\t{\n\t\t\tid: \"1\"\n\t\t}\n\t]\n}\n"
	f, err := Parse([]byte(in))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := string(f.Bytes()); got != in {
		t.Fatalf("emit = %q", got)
	}
}

// TestCRLFvsLF pins that CRLF and LF files round-trip to their own endings.
func TestCRLFvsLF(t *testing.T) {
	crlf := "{\r\n\tid: \"1\"\r\n}\r\n"
	f, err := Parse([]byte(crlf))
	if err != nil {
		t.Fatalf("parse CRLF: %v", err)
	}
	if got := string(f.Bytes()); got != crlf {
		t.Fatalf("CRLF emit = %q", got)
	}
	lf := "{\n\tid: \"1\"\n}\n"
	f, err = Parse([]byte(lf))
	if err != nil {
		t.Fatalf("parse LF: %v", err)
	}
	if got := string(f.Bytes()); got != lf {
		t.Fatalf("LF emit = %q", got)
	}
}

// TestCommaQuirkPreserved pins the merged-book lang artifact: fields written
// with trailing commas and a stray lone-comma line must survive verbatim.
func TestCommaQuirkPreserved(t *testing.T) {
	in := "{\r\n,\r\n\ta: \"1\",\r\n\tb: \"2\"\r\n}\r\n"
	f, err := Parse([]byte(in))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := string(f.Bytes()); got != in {
		t.Fatalf("emit = %q", got)
	}
}

// TestUnknownFieldsInOrder pins that fields the model does not understand are
// kept in document order, not sorted or dropped.
func TestUnknownFieldsInOrder(t *testing.T) {
	in := "{\n\tzeta: 1\n\talpha: 2\n\tmid: { inner: 3 }\n\tdelta: [4 5]\n}\n"
	f, err := Parse([]byte(in))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	c := f.Root.(*Compound)
	var keys []string
	for _, fld := range c.Fields {
		keys = append(keys, fld.Key)
	}
	want := "zeta,alpha,mid,delta"
	if got := strings.Join(keys, ","); got != want {
		t.Fatalf("order = %s, want %s", got, want)
	}
}
