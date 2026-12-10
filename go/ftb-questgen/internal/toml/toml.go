// Package toml implements a minimal TOML subset parser for packwiz-format
// metadata: packwiz pack entries (mods/*.toml) and Prism launcher instances
// (mods/.index/*.toml), which use the same format. It exists because the
// project is stdlib-only until M8 (PLAN §5) and the full TOML surface is
// larger than these files ever need.
//
// # Supported
//
//   - Line endings: LF, CRLF; trailing lone CR is an error.
//   - Comments: # to end of line, including inside multi-line arrays.
//   - Tables: [a] and [a.b.c] headers; keys and values below each header are
//     scoped to it, as in TOML. Top-level keys must appear before the first
//     header (TOML rule).
//   - Arrays of tables: [[a]] and [[a.b]] headers — the real Prism/packwiz
//     metadata uses them ([[x-prismlauncher-dependencies]] follows
//     [update.curseforge] in every Prism-managed .pw.toml, dni 2026-12-10).
//     Each [[a]] appends a fresh table to the array at a; consumers read it
//     as a KindArray of KindTable values. Sub-tables of the LAST element
//     ([a.b] after [[a]]) scope into that element, as in TOML — the reader
//     needs only the flat shape, so the nested-header case is accepted but
//     unexercised by fixtures.
//   - Keys: bare ([A-Za-z0-9_-]+, which covers x-prismlauncher-loaders and
//     mod-id), basic-quoted ("..."), literal-quoted ('...'), and dotted
//     (a.b.c). Whitespace around dots is allowed.
//   - Values: basic strings ("...", escapes \b \t \n \f \r \" \\ \uXXXX
//     \UXXXXXXXX), literal strings ('...', no escapes, no newlines),
//     integers (decimal, 0x/0o/0b, optional sign, _ digit separators),
//     booleans (true/false), and arrays ([...] spanning lines, nested, with
//     comments and trailing commas).
//   - Errors carry the 1-based line: toml.Error{Line, Msg}.
//
// # Rejected (clear error, never silently misread)
//
//   - Multi-line strings (""" and ”') and multi-line literal strings.
//   - Floats (1.5, 1e5), dates and times (2024-01-02, 07:32:00).
//   - Inline tables ({ a = 1 }).
//   - Unknown escape sequences, surrogates in \u escapes, control characters
//     in strings (tab excepted).
//   - Duplicate keys and table redefinitions.
//
// # Documented deviations from TOML 1.0
//
// These are deliberate tolerances for hand-written files; each is a case
// full TOML forbids but this parser accepts, and none can turn a valid file
// into different data:
//
//   - Underscore placement in integers is not validated (1__0 parses as 10);
//     leading zeros are accepted (007 = 7).
//   - 0X/0O/0B uppercase radix prefixes are accepted (TOML wants lowercase).
//   - Dotted-key tables may later be formalized or extended with [headers]
//     (TOML 1.0 restricts which of these mixes is legal). Redefinition is
//     still caught where it matters: a header may appear once, a key may be
//     defined once, and no key may be both a value and a table.
//
// # Values are preserved, not coerced
//
// Strings keep their exact bytes; integers become int64 per TOML semantics
// (0x10 is the integer 16); murmur2 hashes written as strings stay strings.
// Tables remember document order (Table.Keys) and every value remembers its
// source line (Value.Line) so callers can point at mistakes.
//
// The API is Parse plus read-only accessors; this package never writes TOML.
package toml

import (
	"fmt"
	"strconv"
	"strings"
)

// Kind is the TOML type of a Value.
type Kind uint8

// The supported kinds. KindTable is a nested table, reached through
// Value.Table.
const (
	KindString Kind = iota
	KindInteger
	KindBool
	KindArray
	KindTable
)

// String names the kind for error messages ("string", "integer", ...).
func (k Kind) String() string {
	switch k {
	case KindString:
		return "string"
	case KindInteger:
		return "integer"
	case KindBool:
		return "boolean"
	case KindArray:
		return "array"
	case KindTable:
		return "table"
	}
	return "unknown"
}

// Value is one parsed TOML value. Exactly the field matching Kind is set
// (Table for KindTable, Array for KindArray, and so on). Line is the
// 1-based source line where the value starts, for error messages.
type Value struct {
	Kind  Kind
	Line  int
	Str   string   // KindString
	Int   int64    // KindInteger
	Bool  bool     // KindBool
	Array []*Value // KindArray, never nil
	Table *Table   // KindTable, never nil
}

// TableValue returns the nested table for a KindTable value, or nil.
func (v *Value) TableValue() *Table {
	if v == nil || v.Kind != KindTable {
		return nil
	}
	return v.Table
}

// Table is a parsed TOML table: an ordered map of key to Value. Order is
// document order, so output built from it is deterministic without sorting.
type Table struct {
	keys     []string
	vals     map[string]*Value
	explicit bool // defined by a [header], not implicitly by dotted keys
}

func newTable() *Table {
	return &Table{vals: make(map[string]*Value)}
}

// Get returns the value for key and whether it exists.
func (t *Table) Get(key string) (*Value, bool) {
	v, ok := t.vals[key]
	return v, ok
}

// Keys returns the table's keys in document order. The slice is a copy.
func (t *Table) Keys() []string {
	out := make([]string, len(t.keys))
	copy(out, t.keys)
	return out
}

// Error is a parse error with the 1-based line it was detected on.
type Error struct {
	Line int    // 1-based; 0 means "before the first line"
	Msg  string // already formatted detail
}

func (e *Error) Error() string {
	return fmt.Sprintf("toml: line %d: %s", e.Line, e.Msg)
}

type parser struct {
	src  []byte
	pos  int
	line int
}

// Parse parses a TOML subset document (see the package comment) and returns
// the root table. It returns *Error for all parse failures.
func Parse(data []byte) (*Table, error) {
	p := &parser{src: data, line: 1}
	root := newTable()
	cur := root
	for {
		p.skipBlank()
		if p.eof() {
			return root, nil
		}
		if p.peek() == '[' {
			p.advance() // '['
			isAOT := false
			if !p.eof() && p.peek() == '[' {
				isAOT = true
				p.advance() // second '['
			}
			path, err := p.parseKeyPath()
			if err != nil {
				return nil, err
			}
			if err := p.expect(']'); err != nil {
				return nil, err
			}
			if isAOT {
				if err := p.expect(']'); err != nil {
					return nil, err
				}
			}
			if err := p.expectEOL(); err != nil {
				return nil, err
			}
			if isAOT {
				cur, err = root.openTableArray(path, p.line)
			} else {
				cur, err = root.openTable(path, p.line)
			}
			if err != nil {
				return nil, err
			}
			continue
		}
		path, err := p.parseKeyPath()
		if err != nil {
			return nil, err
		}
		if err := p.expect('='); err != nil {
			return nil, err
		}
		p.skipSpaces() // the value must start on the key's line (TOML rule)
		v, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		if err := cur.define(path, v); err != nil {
			return nil, err
		}
		if err := p.expectEOL(); err != nil {
			return nil, err
		}
	}
}

// openTable resolves an absolute [a.b.c] header path from root, creating
// implicit tables as needed, and returns the target table. An existing
// non-table value along the path, or a redefinition of an explicit table,
// is an error.
func (t *Table) openTable(path []string, line int) (*Table, error) {
	cur := t
	for i, key := range path {
		if v, ok := cur.vals[key]; ok {
			// An intermediate path element that holds an array of
			// tables ([[a]] followed by [a.b]) scopes into the LAST
			// element, as in TOML. A final element must not ([a] after
			// [[a]] is a redefinition — the array cannot become a table).
			if v.Kind == KindArray && i < len(path)-1 &&
				len(v.Array) > 0 && v.Array[len(v.Array)-1].Kind == KindTable {
				cur = v.Array[len(v.Array)-1].Table
				continue
			}
			if v.Kind == KindArray && i == len(path)-1 {
				return nil, &Error{line, fmt.Sprintf("table [%s] redefined", strings.Join(path, "."))}
			}
			if v.Kind != KindTable {
				return nil, &Error{line, fmt.Sprintf("key %q is a %s, not a table", strings.Join(path[:i+1], "."), v.Kind)}
			}
			cur = v.Table
			continue
		}
		nt := newTable()
		cur.vals[key] = &Value{Kind: KindTable, Line: line, Table: nt}
		cur.keys = append(cur.keys, key)
		cur = nt
	}
	if cur.explicit {
		return nil, &Error{line, fmt.Sprintf("table [%s] redefined", strings.Join(path, "."))}
	}
	cur.explicit = true
	return cur, nil
}

// openTableArray handles a [[a.b]] header: it appends a fresh table to the
// array of tables at a.b and returns it as the current table. The array
// itself is a KindArray value whose elements are KindTable values. Only the
// last element of a dotted path may be the array; intermediate elements are
// plain tables. Re-defining a non-array key as an array (or vice versa) is
// an error, as in TOML.
func (t *Table) openTableArray(path []string, line int) (*Table, error) {
	cur := t
	for i := 0; i < len(path)-1; i++ {
		if v, ok := cur.vals[path[i]]; ok {
			if v.Kind != KindTable {
				return nil, &Error{line, fmt.Sprintf("key %q is a %s, not a table", strings.Join(path[:i+1], "."), v.Kind)}
			}
			cur = v.Table
			continue
		}
		nt := newTable()
		cur.vals[path[i]] = &Value{Kind: KindTable, Line: line, Table: nt}
		cur.keys = append(cur.keys, path[i])
		cur = nt
	}
	last := path[len(path)-1]
	if v, ok := cur.vals[last]; ok {
		if v.Kind != KindArray || len(v.Array) == 0 || v.Array[0].Kind != KindTable {
			return nil, &Error{line, fmt.Sprintf("key %q is a %s, cannot extend it as an array of tables", strings.Join(path, "."), v.Kind)}
		}
		elem := newTable()
		elem.explicit = true
		v.Array = append(v.Array, &Value{Kind: KindTable, Line: line, Table: elem})
		return elem, nil
	}
	elem := newTable()
	elem.explicit = true
	cur.vals[last] = &Value{
		Kind:  KindArray,
		Line:  line,
		Array: []*Value{{Kind: KindTable, Line: line, Table: elem}},
	}
	cur.keys = append(cur.keys, last)
	return elem, nil
}

// define stores v at the dotted path inside t, creating implicit tables for
// intermediate segments. A final key that already exists, or an intermediate
// that is not a table, is an error.
func (t *Table) define(path []string, v *Value) error {
	cur := t
	for i := 0; i < len(path)-1; i++ {
		key := path[i]
		if existing, ok := cur.vals[key]; ok {
			if existing.Kind != KindTable {
				return &Error{v.Line, fmt.Sprintf("key %q is a %s, not a table", strings.Join(path[:i+1], "."), existing.Kind)}
			}
			cur = existing.Table
			continue
		}
		nt := newTable()
		cur.vals[key] = &Value{Kind: KindTable, Line: v.Line, Table: nt}
		cur.keys = append(cur.keys, key)
		cur = nt
	}
	last := path[len(path)-1]
	if _, ok := cur.vals[last]; ok {
		return &Error{v.Line, fmt.Sprintf("duplicate key %q", strings.Join(path, "."))}
	}
	cur.vals[last] = v
	cur.keys = append(cur.keys, last)
	return nil
}

func (p *parser) eof() bool  { return p.pos >= len(p.src) }
func (p *parser) peek() byte { return p.src[p.pos] }

func (p *parser) peekAt(n int) byte {
	if p.pos+n < len(p.src) {
		return p.src[p.pos+n]
	}
	return 0
}

func (p *parser) advance() byte {
	b := p.src[p.pos]
	p.pos++
	if b == '\n' {
		p.line++
	}
	return b
}

func (p *parser) errorf(format string, args ...any) *Error {
	return &Error{Line: p.line, Msg: fmt.Sprintf(format, args...)}
}

// skipSpaces consumes spaces and tabs on the current line.
func (p *parser) skipSpaces() {
	for !p.eof() && (p.peek() == ' ' || p.peek() == '\t') {
		p.advance()
	}
}

// skipComment consumes '#' through end of line, inclusive.
func (p *parser) skipComment() {
	for !p.eof() && p.peek() != '\n' {
		p.advance()
	}
	if !p.eof() {
		p.advance() // the newline
	}
}

// skipBlank consumes whitespace, newlines and comments.
func (p *parser) skipBlank() {
	for !p.eof() {
		switch b := p.peek(); {
		case b == ' ' || b == '\t':
			p.advance()
		case b == '#':
			p.skipComment()
		case b == '\n':
			p.advance()
		case b == '\r':
			p.advance()
			if !p.eof() && p.peek() == '\n' {
				p.advance()
			}
		default:
			return
		}
	}
}

// expect consumes exactly one byte c, after any same-line whitespace.
func (p *parser) expect(c byte) error {
	p.skipSpaces()
	if p.eof() {
		return p.errorf("expected '%c', reached end of file", c)
	}
	if p.peek() != c {
		return p.errorf("expected '%c', found %q", c, string(rune(p.peek())))
	}
	p.advance()
	return nil
}

// expectEOL enforces the TOML rule that a key/value pair and a table header
// end at the end of their line: same-line whitespace, then an optional
// comment, then a newline or EOF.
func (p *parser) expectEOL() error {
	p.skipSpaces()
	if p.eof() {
		return nil
	}
	switch p.peek() {
	case '#':
		p.skipComment()
		return nil
	case '\n':
		p.advance()
		return nil
	case '\r':
		p.advance()
		if !p.eof() && p.peek() == '\n' {
			p.advance()
			return nil
		}
		return p.errorf("bare CR: use LF or CRLF line endings")
	default:
		return p.errorf("expected end of line, found %q", string(rune(p.peek())))
	}
}

// parseKeyPath parses a dotted key: bare, basic-quoted or literal-quoted
// segments separated by '.'. Same-line whitespace around dots is allowed.
func (p *parser) parseKeyPath() ([]string, error) {
	var path []string
	for {
		key, err := p.parseKey()
		if err != nil {
			return nil, err
		}
		path = append(path, key)
		p.skipSpaces()
		if p.eof() || p.peek() != '.' {
			return path, nil
		}
		p.advance() // '.'
		p.skipSpaces()
	}
}

// parseKey parses one key segment.
func (p *parser) parseKey() (string, error) {
	if p.eof() {
		return "", p.errorf("expected a key, reached end of file")
	}
	switch p.peek() {
	case '"':
		return p.parseBasicString()
	case '\'':
		return p.parseLiteralString()
	case '=':
		return "", p.errorf("expected a key, found %q", "=")
	}
	start := p.pos
	for !p.eof() && isBareKeyByte(p.peek()) {
		p.advance()
	}
	if p.pos == start {
		return "", p.errorf("expected a key, found %q", string(rune(p.peek())))
	}
	return string(p.src[start:p.pos]), nil
}

func isBareKeyByte(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '-' || b == '_'
}

// parseValue parses one value. The value must start on the current line;
// only arrays may span lines after their opening bracket.
func (p *parser) parseValue() (*Value, error) {
	if p.eof() {
		return nil, p.errorf("expected a value, reached end of file")
	}
	line := p.line
	var v *Value
	var err error
	switch c := p.peek(); {
	case c == '"':
		if p.peekAt(1) == '"' && p.peekAt(2) == '"' {
			return nil, p.errorf("multi-line strings are not supported by this parser")
		}
		s, e := p.parseBasicString()
		v, err = &Value{Kind: KindString, Str: s}, e
	case c == '\'':
		if p.peekAt(1) == '\'' && p.peekAt(2) == '\'' {
			return nil, p.errorf("multi-line strings are not supported by this parser")
		}
		s, e := p.parseLiteralString()
		v, err = &Value{Kind: KindString, Str: s}, e
	case c == '[':
		a, e := p.parseArray(line)
		v, err = a, e
	case c == '{':
		return nil, p.errorf("inline tables are not supported by this parser")
	case c == 't' || c == 'f':
		b, e := p.parseBool()
		v, err = &Value{Kind: KindBool, Bool: b}, e
	case c >= '0' && c <= '9' || c == '+' || c == '-':
		i, e := p.parseInteger()
		v, err = &Value{Kind: KindInteger, Int: i}, e
	default:
		return nil, p.errorf("expected a value, found %q", string(rune(c)))
	}
	if err != nil {
		return nil, err
	}
	v.Line = line
	return v, nil
}

// parseBool consumes the words true and false.
func (p *parser) parseBool() (bool, error) {
	start, startLine := p.pos, p.line
	for !p.eof() && isBareKeyByte(p.peek()) {
		p.advance()
	}
	switch word := string(p.src[start:p.pos]); word {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, &Error{startLine, fmt.Sprintf("expected a value, found %q (only true/false words start with t/f)", word)}
	}
}

// parseInteger consumes an integer token: optional sign, then decimal
// digits, a 0x/0o/0b radix prefix, or _ digit separators. Floats, dates and
// times are rejected so they can never be silently misread.
func (p *parser) parseInteger() (int64, error) {
	start, startLine := p.pos, p.line
	for !p.eof() && isNumberByte(p.peek()) {
		p.advance()
	}
	tok := string(p.src[start:p.pos])

	sign := int64(1)
	body := tok
	if body[0] == '+' || body[0] == '-' {
		if body[0] == '-' {
			sign = -1
		}
		body = body[1:]
	}
	if strings.ContainsAny(body, ".:") {
		return 0, &Error{startLine, fmt.Sprintf("floats, dates and times are not supported by this parser (%q)", tok)}
	}
	base := 10
	switch {
	case strings.HasPrefix(body, "0x"), strings.HasPrefix(body, "0X"):
		base, body = 16, body[2:]
	case strings.HasPrefix(body, "0o"), strings.HasPrefix(body, "0O"):
		base, body = 8, body[2:]
	case strings.HasPrefix(body, "0b"), strings.HasPrefix(body, "0B"):
		base, body = 2, body[2:]
	}
	clean := strings.ReplaceAll(body, "_", "")
	if clean == "" {
		return 0, &Error{startLine, fmt.Sprintf("invalid integer %q", tok)}
	}
	if base == 10 {
		for i := 0; i < len(clean); i++ {
			if clean[i] < '0' || clean[i] > '9' {
				return 0, &Error{startLine, fmt.Sprintf("floats, dates and times are not supported by this parser (%q)", tok)}
			}
		}
	}
	// Hex digits legitimately contain e/a-f; base-10 non-digits were
	// rejected by the loop above.
	u, err := strconv.ParseUint(clean, base, 64)
	if err != nil {
		return 0, &Error{startLine, fmt.Sprintf("invalid integer %q: %v", tok, err)}
	}
	switch {
	case sign > 0 && u > 1<<63-1:
		return 0, &Error{startLine, fmt.Sprintf("integer %q overflows int64", tok)}
	case sign < 0 && u > 1<<63:
		return 0, &Error{startLine, fmt.Sprintf("integer %q overflows int64", tok)}
	}
	if sign < 0 {
		return -int64(u), nil
	}
	return int64(u), nil
}

// isNumberByte covers the characters an integer token may contain, including
// radix prefixes and separators; anything else in the token (like the '-' of
// a date, or the '.' of a float) makes the token invalid above.
func isNumberByte(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F' ||
		b == 'x' || b == 'X' || b == 'o' || b == 'O' || b == 'b' || b == 'B' ||
		b == '+' || b == '-' || b == '_' || b == '.' || b == ':'
}

// parseArray consumes [ values ], spanning lines, with comments and trailing
// commas. Nested arrays and mixed element kinds are allowed, as in TOML.
func (p *parser) parseArray(line int) (*Value, error) {
	p.advance() // '['
	arr := &Value{Kind: KindArray, Array: []*Value{}}
	for {
		p.skipBlank()
		if p.eof() {
			return nil, &Error{p.line, fmt.Sprintf("unterminated array (started on line %d)", line)}
		}
		if p.peek() == ']' {
			p.advance()
			return arr, nil
		}
		v, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		arr.Array = append(arr.Array, v)
		p.skipBlank()
		if p.eof() {
			return nil, &Error{p.line, fmt.Sprintf("unterminated array (started on line %d)", line)}
		}
		switch p.peek() {
		case ',':
			p.advance()
		case ']':
			p.advance()
			return arr, nil
		default:
			return nil, p.errorf("expected ',' or ']' in array, found %q", string(rune(p.peek())))
		}
	}
}

// parseBasicString consumes a "..." string with TOML escape sequences.
func (p *parser) parseBasicString() (string, error) {
	p.advance() // opening quote
	var sb strings.Builder
	for {
		if p.eof() {
			return "", p.errorf("unterminated string")
		}
		switch b := p.peek(); {
		case b == '"':
			p.advance()
			return sb.String(), nil
		case b == '\\':
			p.advance()
			s, err := p.parseEscape()
			if err != nil {
				return "", err
			}
			sb.WriteString(s)
		case b == '\n' || b == '\r':
			return "", p.errorf("newline in basic string (multi-line strings are not supported by this parser)")
		case b < 0x20 && b != '\t' || b == 0x7f:
			return "", p.errorf("control character 0x%02X in string", b)
		default:
			sb.WriteByte(b)
			p.advance()
		}
	}
}

// parseEscape consumes one escape sequence after the backslash.
func (p *parser) parseEscape() (string, error) {
	if p.eof() {
		return "", p.errorf("unterminated escape sequence")
	}
	c := p.advance()
	switch c {
	case 'b':
		return "\b", nil
	case 't':
		return "\t", nil
	case 'n':
		return "\n", nil
	case 'f':
		return "\f", nil
	case 'r':
		return "\r", nil
	case '"':
		return "\"", nil
	case '\\':
		return "\\", nil
	case 'u', 'U':
		width := 4
		if c == 'U' {
			width = 8
		}
		cp, err := p.parseHex(width)
		if err != nil {
			return "", err
		}
		if cp >= 0xD800 && cp <= 0xDFFF {
			return "", p.errorf("surrogate escape \\%c is not supported", c)
		}
		if cp > 0x10FFFF {
			return "", p.errorf("escape \\%c out of Unicode range", c)
		}
		return string(rune(cp)), nil
	default:
		return "", p.errorf("unknown escape \\%c", c)
	}
}

// parseHex consumes exactly width hex digits after a \u or \U.
func (p *parser) parseHex(width int) (int64, error) {
	if p.pos+width > len(p.src) {
		return 0, p.errorf("unterminated \\u escape")
	}
	hex := string(p.src[p.pos : p.pos+width])
	for i := 0; i < width; i++ {
		if !isHexDigit(p.src[p.pos+i]) {
			return 0, p.errorf("invalid hex digit %q in \\u escape", string(rune(p.src[p.pos+i])))
		}
	}
	p.pos += width
	n, err := strconv.ParseInt(hex, 16, 64)
	if err != nil {
		return 0, p.errorf("invalid \\u escape %q", hex)
	}
	return n, nil
}

func isHexDigit(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F'
}

// parseLiteralString consumes a '...' string: bytes as-is, no escapes, no
// newlines. Tab is allowed; other control characters are rejected.
func (p *parser) parseLiteralString() (string, error) {
	p.advance() // opening quote
	start := p.pos
	for {
		if p.eof() {
			return "", p.errorf("unterminated string")
		}
		switch b := p.peek(); {
		case b == '\'':
			s := string(p.src[start:p.pos])
			p.advance()
			return s, nil
		case b == '\n' || b == '\r':
			return "", p.errorf("newline in literal string (multi-line strings are not supported by this parser)")
		case b < 0x20 && b != '\t' || b == 0x7f:
			return "", p.errorf("control character 0x%02X in string", b)
		default:
			p.advance()
		}
	}
}
