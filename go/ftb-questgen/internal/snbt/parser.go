package snbt

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// Parse parses one SNBT document. It fails on unterminated strings, unknown
// escape sequences, unbalanced containers, missing colons/values and any
// non-trivia bytes after the root value — a book that only "mostly parses"
// is not trustworthy to rewrite.
func Parse(data []byte) (File, error) {
	p := &parser{data: data}
	lead, err := p.skip()
	if err != nil {
		return File{}, err
	}
	if p.pos >= len(p.data) {
		return File{}, p.errorAt(p.pos, "no value found")
	}
	root, err := p.parseValue()
	if err != nil {
		return File{}, err
	}
	trail, err := p.skip()
	if err != nil {
		return File{}, err
	}
	if p.pos != len(p.data) {
		return File{}, p.errorAt(p.pos, "unexpected bytes after value")
	}
	return File{Lead: lead, Root: root, Trail: trail}, nil
}

type parser struct {
	data []byte
	pos  int
}

func (p *parser) errorAt(pos int, msg string) error {
	line := 1 + bytes.Count(p.data[:pos], []byte{'\n'})
	col := pos - (bytes.LastIndexByte(p.data[:pos], '\n') + 1) + 1
	return fmt.Errorf("snbt: %s at line %d, column %d", msg, line, col)
}

// skip consumes and returns one run of trivia: spaces, tabs, newlines, `#`
// and `//` comments (both running to end of line), and stray separator
// commas — SNBT fields are newline-separated, but FTB Library and hand-edited
// books contain commas, and real artifacts (e.g. the merged-book lang file)
// have stray ones. Trivia is returned verbatim and re-emitted verbatim.
func (p *parser) skip() (string, error) {
	start := p.pos
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ',':
			p.pos++
		case c == '#':
			for p.pos < len(p.data) && p.data[p.pos] != '\n' {
				p.pos++
			}
		case c == '/' && p.pos+1 < len(p.data) && p.data[p.pos+1] == '/':
			for p.pos < len(p.data) && p.data[p.pos] != '\n' {
				p.pos++
			}
		default:
			return string(p.data[start:p.pos]), nil
		}
	}
	return string(p.data[start:p.pos]), nil
}

func (p *parser) peek() (byte, bool) {
	if p.pos >= len(p.data) {
		return 0, false
	}
	return p.data[p.pos], true
}

func (p *parser) parseValue() (Value, error) {
	c, ok := p.peek()
	if !ok {
		return nil, p.errorAt(p.pos, "unexpected end of input")
	}
	switch c {
	case '{':
		return p.parseCompound()
	case '[':
		return p.parseList()
	case '"':
		s, err := p.parseString()
		if err != nil {
			return nil, err
		}
		return s, nil
	default:
		if !isWordByte(c) {
			return nil, p.errorAt(p.pos, "expected a value")
		}
		return p.parseWord()
	}
}

func (p *parser) parseCompound() (*Compound, error) {
	p.pos++ // consume '{'
	lead, err := p.skip()
	if err != nil {
		return nil, err
	}
	c := &Compound{}
	if next, ok := p.peek(); ok && next == '}' {
		p.pos++
		c.Gap = lead
		return c, nil
	}
	for {
		f := Field{Lead: lead}
		f.KeyRaw, f.Key, err = p.parseKey()
		if err != nil {
			return nil, err
		}
		if f.KeyTrail, err = p.skip(); err != nil {
			return nil, err
		}
		if next, ok := p.peek(); !ok || next != ':' {
			return nil, p.errorAt(p.pos, "expected ':' after key "+strconv.Quote(f.Key))
		}
		p.pos++ // consume ':'
		if f.Infix, err = p.skip(); err != nil {
			return nil, err
		}
		if f.Value, err = p.parseValue(); err != nil {
			return nil, err
		}
		c.Fields = append(c.Fields, f)

		if lead, err = p.skip(); err != nil {
			return nil, err
		}
		next, ok := p.peek()
		if !ok {
			return nil, p.errorAt(p.pos, "unterminated compound (missing '}')")
		}
		if next == '}' {
			p.pos++
			c.CloseTrail = lead
			return c, nil
		}
		if next != '"' && !isWordByte(next) {
			return nil, p.errorAt(p.pos, "expected key")
		}
	}
}

func (p *parser) parseList() (*List, error) {
	p.pos++ // consume '['
	lead, err := p.skip()
	if err != nil {
		return nil, err
	}
	l := &List{}
	if next, ok := p.peek(); ok && next == ']' {
		p.pos++
		l.Gap = lead
		return l, nil
	}
	for {
		v, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		l.Items = append(l.Items, Item{Lead: lead, Value: v})

		if lead, err = p.skip(); err != nil {
			return nil, err
		}
		next, ok := p.peek()
		if !ok {
			return nil, p.errorAt(p.pos, "unterminated list (missing ']')")
		}
		if next == ']' {
			p.pos++
			l.CloseTrail = lead
			return l, nil
		}
		if next != '{' && next != '[' && next != '"' && !isWordByte(next) {
			return nil, p.errorAt(p.pos, "expected list item")
		}
	}
}

// parseKey reads an unquoted identifier or a quoted string key.
func (p *parser) parseKey() (raw, name string, err error) {
	if next, ok := p.peek(); ok && next == '"' {
		s, err := p.parseString()
		if err != nil {
			return "", "", err
		}
		return s.Raw, s.Text(), nil
	}
	start := p.pos
	for p.pos < len(p.data) && isWordByte(p.data[p.pos]) {
		p.pos++
	}
	if p.pos == start {
		return "", "", p.errorAt(p.pos, "expected key")
	}
	raw = string(p.data[start:p.pos])
	return raw, raw, nil
}

// parseWord reads an unquoted scalar token and classifies it. The raw text is
// what round-trips; classification is best-effort for typed reads.
func (p *parser) parseWord() (*Scalar, error) {
	start := p.pos
	for p.pos < len(p.data) && isWordByte(p.data[p.pos]) {
		p.pos++
	}
	if p.pos == start {
		return nil, p.errorAt(p.pos, "expected a value")
	}
	raw := string(p.data[start:p.pos])
	return &Scalar{Kind: classify(raw), Raw: raw}, nil
}

// isWordByte matches the unquoted-token character set used by SNBT:
// alphanumerics, underscore, plus, minus and dot. Lang keys keep their dots.
func isWordByte(c byte) bool {
	return c >= '0' && c <= '9' ||
		c >= 'a' && c <= 'z' ||
		c >= 'A' && c <= 'Z' ||
		c == '_' || c == '+' || c == '-' || c == '.'
}

// classify assigns a Kind to an unquoted token. Anything that does not parse
// as one of the number forms stays KindIdent — its Raw text is preserved
// either way, so classification can never corrupt a round-trip. Single-digit
// tokens go through the same switch: a bare `0` has no suffix letter, and
// the body-empty cases parse-fail back to KindIdent.
func classify(w string) Kind {
	switch w {
	case "true", "false":
		return KindBool
	}
	body, suffix := w[:len(w)-1], w[len(w)-1]
	switch suffix {
	case 'L', 'l':
		if _, err := strconv.ParseInt(body, 10, 64); err == nil {
			return KindLong
		}
	case 's', 'S':
		if _, err := strconv.ParseInt(body, 10, 16); err == nil {
			return KindShort
		}
	case 'b', 'B':
		if _, err := strconv.ParseInt(body, 10, 8); err == nil {
			return KindByte
		}
	case 'd', 'D':
		if _, err := strconv.ParseFloat(body, 64); err == nil {
			return KindDouble
		}
	case 'f', 'F':
		if _, err := strconv.ParseFloat(body, 64); err == nil {
			return KindFloat
		}
	default:
		if _, err := strconv.ParseInt(w, 10, 64); err == nil {
			return KindInt
		}
	}
	return KindIdent
}

// parseString reads a quoted string, validating every escape. Raw keeps the
// exact source form (quotes included); the decoded text is built during the
// scan.
func (p *parser) parseString() (*Scalar, error) {
	start := p.pos
	p.pos++ // opening quote
	var sb strings.Builder
	for {
		if p.pos >= len(p.data) {
			return nil, p.errorAt(start, "unterminated string")
		}
		c := p.data[p.pos]
		if c == '"' {
			p.pos++
			break
		}
		if c == '\\' {
			p.pos++
			if p.pos >= len(p.data) {
				return nil, p.errorAt(start, "unterminated string")
			}
			switch e := p.data[p.pos]; e {
			case '"', '\\', '/':
				sb.WriteByte(e)
				p.pos++
			case 'b':
				sb.WriteByte('\b')
				p.pos++
			case 'f':
				sb.WriteByte('\f')
				p.pos++
			case 'n':
				sb.WriteByte('\n')
				p.pos++
			case 'r':
				sb.WriteByte('\r')
				p.pos++
			case 't':
				sb.WriteByte('\t')
				p.pos++
			case 'u':
				if p.pos+4 >= len(p.data) {
					return nil, p.errorAt(start, "truncated unicode escape")
				}
				v := 0
				for i := 1; i <= 4; i++ {
					h := p.data[p.pos+i]
					switch {
					case h >= '0' && h <= '9':
						v = v*16 + int(h-'0')
					case h >= 'a' && h <= 'f':
						v = v*16 + int(h-'a'+10)
					case h >= 'A' && h <= 'F':
						v = v*16 + int(h-'A'+10)
					default:
						return nil, p.errorAt(p.pos+i, "invalid unicode escape")
					}
				}
				p.pos += 5
				sb.WriteRune(rune(v))
			default:
				return nil, p.errorAt(p.pos, "invalid escape \\"+string(e))
			}
			continue
		}
		j := p.pos
		for j < len(p.data) && p.data[j] != '"' && p.data[j] != '\\' {
			j++
		}
		sb.Write(p.data[p.pos:j])
		p.pos = j
	}
	return &Scalar{Kind: KindString, Raw: string(p.data[start:p.pos]), text: sb.String()}, nil
}

// unescapeString decodes a quoted SNBT string token. It mirrors the escapes
// the parser accepts and assumes well-formed input.
func unescapeString(raw string) string {
	if len(raw) < 2 {
		return ""
	}
	inner := raw[1 : len(raw)-1]
	if !strings.ContainsRune(inner, '\\') {
		return inner
	}
	var sb strings.Builder
	for i := 0; i < len(inner); i++ {
		if inner[i] != '\\' || i+1 >= len(inner) {
			sb.WriteByte(inner[i])
			continue
		}
		switch e := inner[i+1]; e {
		case '"', '\\', '/':
			sb.WriteByte(e)
			i++
		case 'b':
			sb.WriteByte('\b')
			i++
		case 'f':
			sb.WriteByte('\f')
			i++
		case 'n':
			sb.WriteByte('\n')
			i++
		case 'r':
			sb.WriteByte('\r')
			i++
		case 't':
			sb.WriteByte('\t')
			i++
		case 'u':
			if i+5 < len(inner) {
				if v, ok := parseHex4(inner[i+2 : i+6]); ok {
					sb.WriteRune(rune(v))
					i += 5
					continue
				}
			}
			sb.WriteByte(e)
		default:
			sb.WriteByte(e)
		}
	}
	return sb.String()
}

func parseHex4(s string) (int, bool) {
	v := 0
	for i := 0; i < len(s); i++ {
		h := s[i]
		switch {
		case h >= '0' && h <= '9':
			v = v*16 + int(h-'0')
		case h >= 'a' && h <= 'f':
			v = v*16 + int(h-'a'+10)
		case h >= 'A' && h <= 'F':
			v = v*16 + int(h-'A'+10)
		default:
			return 0, false
		}
	}
	return v, true
}
