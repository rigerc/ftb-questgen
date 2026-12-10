package toml

import (
	"errors"
	"strings"
	"testing"
)

// The fixture entry shapes below mirror testdata/modindex/*.toml: packwiz
// metadata is the contract this parser must satisfy.

func TestParsePackwizEntryShape(t *testing.T) {
	src := `# comment on top
name = "Sodium"
filename = "sodium-fabric-0.5.3.jar"
side = "client"
x-prismlauncher-loaders = ["fabric"]
x-prismlauncher-mc-versions = ["1.20.1", "1.20.2"]
x-prismlauncher-release-type = "release"

[download]
hash-format = "sha512"
hash = "1c9d"
url = "https://cdn.modrinth.com/data/AANobbMI/versions/mc1.20.1-0.5.3/sodium-fabric-0.5.3.jar"

[update]
[update.modrinth]
mod-id = "AANobbMI"
version = "mc1.20.1-0.5.3"
`
	tbl, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	for _, tc := range []struct{ key, want string }{
		{"name", "Sodium"},
		{"filename", "sodium-fabric-0.5.3.jar"},
		{"side", "client"},
		{"x-prismlauncher-release-type", "release"},
	} {
		v, ok := tbl.Get(tc.key)
		if !ok || v.Kind != KindString || v.Str != tc.want {
			t.Errorf("key %q: got (%v, %v), want string %q", tc.key, ok, v, tc.want)
		}
	}

	v, ok := tbl.Get("x-prismlauncher-loaders")
	if !ok || v.Kind != KindArray || len(v.Array) != 1 || v.Array[0].Kind != KindString || v.Array[0].Str != "fabric" {
		t.Errorf("x-prismlauncher-loaders: got %v, want [\"fabric\"]", v)
	}
	v, ok = tbl.Get("x-prismlauncher-mc-versions")
	if !ok || v.Kind != KindArray || len(v.Array) != 2 || v.Array[1].Str != "1.20.2" {
		t.Errorf("x-prismlauncher-mc-versions: got %v, want [\"1.20.1\" \"1.20.2\"]", v)
	}

	dl, ok := tbl.Get("download")
	if !ok || dl.Kind != KindTable {
		t.Fatalf("download: got (%v, %v), want table", ok, dl)
	}
	hf, _ := dl.Table.Get("hash-format")
	if hf.Kind != KindString || hf.Str != "sha512" {
		t.Errorf("download.hash-format: got %v, want sha512", hf)
	}
	url, _ := dl.Table.Get("url")
	if url.Str != "https://cdn.modrinth.com/data/AANobbMI/versions/mc1.20.1-0.5.3/sodium-fabric-0.5.3.jar" {
		t.Errorf("download.url: got %q", url.Str)
	}

	upd, ok := tbl.Get("update")
	if !ok || upd.Kind != KindTable {
		t.Fatalf("update: got (%v, %v), want table", ok, upd)
	}
	mr, ok := upd.Table.Get("modrinth")
	if !ok || mr.Kind != KindTable {
		t.Fatalf("update.modrinth: got (%v, %v), want table", ok, mr)
	}
	id, _ := mr.Table.Get("mod-id")
	if id.Str != "AANobbMI" {
		t.Errorf("update.modrinth.mod-id: got %q", id.Str)
	}
	ver, _ := mr.Table.Get("version")
	if ver.Str != "mc1.20.1-0.5.3" {
		t.Errorf("update.modrinth.version: got %q", ver.Str)
	}
}

func TestParseCurseforgeEntryShape(t *testing.T) {
	src := `name = "Just Enough Items (JEI)"
filename = "jei-1.20.1-forge-15.3.0.4.jar"
side = "both"

[download]
hash-format = "murmur2"
hash = "4027906540"
mode = "metadata:curseforge"

[update]
[update.curseforge]
project-id = 238222
file-id = 5555555
`
	tbl, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	upd, _ := tbl.Get("update")
	cf, ok := upd.Table.Get("curseforge")
	if !ok || cf.Kind != KindTable {
		t.Fatalf("update.curseforge: got (%v, %v), want table", ok, cf)
	}
	pid, _ := cf.Table.Get("project-id")
	if pid.Kind != KindInteger || pid.Int != 238222 {
		t.Errorf("project-id: got %v, want integer 238222", pid)
	}
	fid, _ := cf.Table.Get("file-id")
	if fid.Kind != KindInteger || fid.Int != 5555555 {
		t.Errorf("file-id: got %v, want integer 5555555", fid)
	}
	// murmur2 hashes are strings, never coerced to ints.
	h, _ := tbl.Get("download")
	hash, _ := h.Table.Get("hash")
	if hash.Kind != KindString || hash.Str != "4027906540" {
		t.Errorf("download.hash: got %v, want string \"4027906540\"", hash)
	}
}

// TestArrayOfTables: [[a]] headers append tables to an array value — the
// real Prism/packwiz metadata shape (dni 2026-12-10: every Prism-managed
// .pw.toml carries [[x-prismlauncher-dependencies]] after [update.curseforge],
// and the parser previously rejected the whole file over it).
func TestArrayOfTables(t *testing.T) {
	t.Parallel()
	src := "a = 1\n\n[[deps]]\naddonId = 532610\n\n[[deps]]\naddonId = 901234\ntype = 'REQUIRED'\n"
	tab, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	v, ok := tab.Get("deps")
	if !ok || v.Kind != KindArray || len(v.Array) != 2 {
		t.Fatalf("deps = %+v, want a 2-element array of tables", v)
	}
	for i, elem := range v.Array {
		if elem.Kind != KindTable || elem.Table == nil {
			t.Fatalf("deps[%d] = %v, want a table", i, elem.Kind)
		}
	}
	if got, _ := v.Array[0].Table.Get("addonId"); got.Int != 532610 {
		t.Errorf("deps[0].addonId = %d, want 532610", got.Int)
	}
	if got, _ := v.Array[1].Table.Get("addonId"); got.Int != 901234 {
		t.Errorf("deps[1].addonId = %d, want 901234", got.Int)
	}
	// [a.b] after [[a]] scopes into the last element; [a] after [[a]] is a
	// redefinition error.
	if _, err := Parse([]byte("[[a]]\nx = 1\n[a]\ny = 2")); err == nil || !strings.Contains(err.Error(), "redefined") {
		t.Errorf("[a] after [[a]]: err = %v, want a redefinition error", err)
	}
	if _, err := Parse([]byte("[[a]]\nx = 1\n[a.b]\ny = 2")); err != nil {
		t.Errorf("[a.b] after [[a]]: unexpected error %v", err)
	}
	// A plain value cannot be extended as an array of tables.
	if _, err := Parse([]byte("a = 1\n[[a]]")); err == nil || !strings.Contains(err.Error(), "array of tables") {
		t.Errorf("a = 1 then [[a]]: err = %v, want a kind error", err)
	}
}

func TestParseKeyOrderPreserved(t *testing.T) {
	tbl, err := Parse([]byte("b = 1\na = 2\nc = 3\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := strings.Join(tbl.Keys(), ","); got != "b,a,c" {
		t.Errorf("Keys() = %q, want document order b,a,c", got)
	}
}

func TestParseScalarForms(t *testing.T) {
	src := `hex = 0xdead_beef
oct = 0o755
bin = 0b1010
big = 1_000_000
neg = -17
pos = +42
empty = ""
lit = 'C:\path\with\backslashes'
tab  = "a\tb"
uni  = "caf\u00e9"
`
	tbl, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for _, tc := range []struct {
		key  string
		want int64
	}{
		{"hex", 0xdeadbeef}, {"oct", 0o755}, {"bin", 0b1010},
		{"big", 1_000_000}, {"neg", -17}, {"pos", 42},
	} {
		v, ok := tbl.Get(tc.key)
		if !ok || v.Kind != KindInteger || v.Int != tc.want {
			t.Errorf("%s: got (%v, %v), want integer %d", tc.key, ok, v, tc.want)
		}
	}
	if v, _ := tbl.Get("empty"); v.Kind != KindString || v.Str != "" {
		t.Errorf("empty: got %v, want \"\"", v)
	}
	if v, _ := tbl.Get("lit"); v.Str != `C:\path\with\backslashes` {
		t.Errorf("lit: got %q", v.Str)
	}
	if v, _ := tbl.Get("tab"); v.Str != "a\tb" {
		t.Errorf("tab: got %q", v.Str)
	}
	if v, _ := tbl.Get("uni"); v.Str != "café" {
		t.Errorf("uni: got %q", v.Str)
	}
}

func TestParseMultilineArray(t *testing.T) {
	src := `versions = [
  "1.20.1",  # trailing comment
  "1.20.2",
]
ids = [1, 2, 3,]
nested = [[1, 2], [3]]
`
	tbl, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	v, ok := tbl.Get("versions")
	if !ok || v.Kind != KindArray || len(v.Array) != 2 || v.Array[1].Str != "1.20.2" {
		t.Errorf("versions: got %v", v)
	}
	v, _ = tbl.Get("ids")
	if len(v.Array) != 3 || v.Array[2].Int != 3 {
		t.Errorf("ids: got %v (trailing comma rejected?)", v)
	}
	v, _ = tbl.Get("nested")
	if len(v.Array) != 2 || v.Array[1].Array[0].Int != 3 {
		t.Errorf("nested: got %v", v)
	}
}

func TestParseLineNumbersInErrors(t *testing.T) {
	src := "name = \"ok\"\n\nbad = 1 .\n"
	_, err := Parse([]byte(src))
	if err == nil {
		t.Fatal("want error")
	}
	var tomlErr *Error
	if !errors.As(err, &tomlErr) {
		t.Fatalf("want *toml.Error, got %T: %v", err, err)
	}
	if tomlErr.Line != 3 {
		t.Errorf("Line = %d, want 3", tomlErr.Line)
	}
	if !strings.Contains(err.Error(), "line 3") {
		t.Errorf("message %q must carry the line number", err)
	}
}

func TestParseRejectsUnsupported(t *testing.T) {
	cases := []struct {
		name, src, wantMsg string
	}{
		{"multi-line basic string", "a = \"\"\"\nx\"\"\"", "multi-line"},
		{"multi-line literal string", "a = '''\nx'''", "multi-line"},
		{"float", "a = 1.5", "float"},
		{"float exponent", "a = 1e5", "float"},
		{"date", "a = 2024-01-02", "date"},
		{"time", "a = 07:32:00", "date"},
		{"inline table", "a = { b = 1 }", "inline table"},
		{"unterminated string", "a = \"abc", "unterminated"},
		{"unterminated array", "a = [1, 2", "unterminated array"},
		{"unknown escape", `a = "\q"`, "unknown escape"},
		{"duplicate key", "a = 1\na = 2", "duplicate"},
		{"duplicate table", "[a]\n[a]", "redefined"},
		{"key collision with value", "a = 1\n[a]", "not a table"},
		{"value collision with table", "[a.b]\nc = 1\n[a]\nb.c = 2\n", "duplicate"},
		{"missing equals", "a 1", "expected '='"},
		{"missing value", "a =", "expected a value"},
		{"newline in string", "a = \"x\ny\"", "newline"},
		{"control char in string", "a = \"x\x01y\"", "control character"},
		{"surrogate escape", `a = "\ud800"`, "surrogate"},
		{"bare CR", "a = 1\r2024", "CR"},
		{"empty key", "= 1", "expected a key"},
	}
	for _, tc := range cases {
		_, err := Parse([]byte(tc.src))
		if err == nil {
			t.Errorf("%s: Parse succeeded, want error", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.wantMsg) {
			t.Errorf("%s: error %q does not mention %q", tc.name, err, tc.wantMsg)
		}
		if !strings.Contains(err.Error(), "toml: line ") {
			t.Errorf("%s: error %q must carry a line number", tc.name, err)
		}
	}
}

func TestParseEmptyAndCommentsOnly(t *testing.T) {
	for _, src := range []string{"", "\n", "# only a comment\n", "\r\n# CRLF comment\r\n"} {
		tbl, err := Parse([]byte(src))
		if err != nil {
			t.Errorf("Parse(%q): %v", src, err)
			continue
		}
		if n := len(tbl.Keys()); n != 0 {
			t.Errorf("Parse(%q): %d keys, want 0", src, n)
		}
	}
}

func TestParseCRLF(t *testing.T) {
	tbl, err := Parse([]byte("name = \"Sodium\"\r\nside = \"client\"\r\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if v, _ := tbl.Get("side"); v.Str != "client" {
		t.Errorf("side = %q", v.Str)
	}
}
