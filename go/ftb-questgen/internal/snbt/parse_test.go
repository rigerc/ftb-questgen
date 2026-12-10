package snbt

import (
	"strings"
	"testing"
)

func TestParseErrors(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"unterminated string", "{\n\tkey: \"abc\n"},
		{"bad escape", "{\n\tkey: \"a\\q\"\n}"},
		{"truncated unicode escape", "{\n\tkey: \"\\u00\"\n}"},
		{"unclosed compound", "{\n\tkey: 1\n"},
		{"unclosed list", "{ list: [1 2 "},
		{"missing colon", "{ key 1 }"},
		{"missing value", "{ key: }"},
		{"garbage after root", "{ a: 1 } oops"},
		{"empty input", ""},
		{"stray close", "}"},
		{"missing key", "{ : 1 }"},
		{"colon in unquoted token", "{ v: minecraft:stone }"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.in)); err == nil {
				t.Fatalf("Parse(%q) succeeded, want error", tc.in)
			}
		})
	}
}

func TestParseErrorPosition(t *testing.T) {
	_, err := Parse([]byte("{\n\tkey: \"abc\n}"))
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("error %q lacks line info", err)
	}
}

func TestScalarKinds(t *testing.T) {
	cases := []struct {
		in   string
		kind Kind
	}{
		{"42", KindInt},
		{"2492709722703021786L", KindLong},
		{"-1L", KindLong},
		{"-0.75d", KindDouble},
		{"2d", KindDouble},
		{"1.5f", KindFloat},
		{"1b", KindByte},
		{"true", KindBool},
		{"false", KindBool},
		{"item", KindIdent},
		{"-", KindIdent},
		{"ftbquests.book", KindIdent},
		{"v1.2+beta", KindIdent},
	}
	for _, tc := range cases {
		f, err := Parse([]byte("{ v: " + tc.in + " }"))
		if err != nil {
			t.Fatalf("parse { v: %s }: %v", tc.in, err)
		}
		sc := f.Root.(*Compound).Fields[0].Value.(*Scalar)
		if sc.Kind != tc.kind {
			t.Errorf("%s: kind = %v, want %v", tc.in, sc.Kind, tc.kind)
		}
	}
}

func TestScalarAccessors(t *testing.T) {
	f, err := Parse([]byte("{\n\ta: \"hello\\nworld\"\n\tb: 128L\n\tc: -0.75d\n\td: true\n\te: item\n}"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	get := func(k string) *Scalar {
		t.Helper()
		v, ok := f.Root.(*Compound).Get(k)
		if !ok {
			t.Fatalf("%s missing", k)
		}
		return v.(*Scalar)
	}
	if s := get("a").Text(); s != "hello\nworld" {
		t.Errorf("a.Text = %q", s)
	}
	if v, err := get("b").Int64(); err != nil || v != 128 {
		t.Errorf("b.Int64 = %d, %v", v, err)
	}
	if v, err := get("c").Float64(); err != nil || v != -0.75 {
		t.Errorf("c.Float64 = %v, %v", v, err)
	}
	if v, err := get("d").Bool(); err != nil || !v {
		t.Errorf("d.Bool = %v, %v", v, err)
	}
	if s := get("e").Text(); s != "item" {
		t.Errorf("e.Text = %q", s)
	}
	// Overflow: raw preserved, typed read fails (a high-bit id must never be
	// silently reinterpreted).
	f2, err := Parse([]byte("{ v: 18446744073709551615 }"))
	if err != nil {
		t.Fatalf("parse overflow: %v", err)
	}
	sc := f2.Root.(*Compound).Fields[0].Value.(*Scalar)
	if _, err := sc.Int64(); err == nil {
		t.Error("Int64 on overflowing int should fail")
	}
	if sc.Raw != "18446744073709551615" {
		t.Errorf("raw lost: %q", sc.Raw)
	}
}

func TestCompoundGet(t *testing.T) {
	f, err := Parse([]byte("{ a: 1  \"quoted key\": 2  dotted.key: 3 }"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	c := f.Root.(*Compound)
	if v, ok := c.Get("a"); !ok || v.(*Scalar).Raw != "1" {
		t.Errorf("Get(a) = %v, %v", v, ok)
	}
	if v, ok := c.Get("quoted key"); !ok || v.(*Scalar).Raw != "2" {
		t.Errorf("Get(quoted key) = %v, %v", v, ok)
	}
	if v, ok := c.Get("dotted.key"); !ok || v.(*Scalar).Raw != "3" {
		t.Errorf("Get(dotted.key) = %v, %v", v, ok)
	}
	if _, ok := c.Get("missing"); ok {
		t.Error("Get(missing) should miss")
	}
}

func TestCanonicalScalars(t *testing.T) {
	if got := NewString("a\"b\\c\nd\te\rf").Raw; got != `"a\"b\\c\nd\te\rf"` {
		t.Errorf("NewString raw = %q", got)
	}
	if got := NewString("é").Raw; got != "\"é\"" {
		t.Errorf("NewString utf8 = %q", got)
	}
	if got := NewString("").Raw; got != `""` {
		t.Errorf("NewString empty = %q", got)
	}
	if got := NewLong(128).Raw; got != "128L" {
		t.Errorf("NewLong raw = %q", got)
	}
	if got := NewInt(42).Raw; got != "42" {
		t.Errorf("NewInt raw = %q", got)
	}
	if got := NewBool(true).Raw; got != "true" {
		t.Errorf("NewBool raw = %q", got)
	}
	if got := NewDouble(-0.75).Raw; got != "-0.75d" {
		t.Errorf("NewDouble raw = %q", got)
	}
}

func TestParseIsDeterministic(t *testing.T) {
	data := []byte("{ a: [1 2 3]  b: { c: \"x\" }  d: 1.5f }")
	f1, err := Parse(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	f2, err := Parse(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !bytesEqual(f1.Bytes(), f2.Bytes()) {
		t.Fatal("parse+emit not deterministic")
	}
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
