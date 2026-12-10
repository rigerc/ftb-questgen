package snbt

import (
	"fmt"
	"strconv"
	"strings"
)

// appendValue re-emits a value. Every piece is stored verbatim by the parser
// and written back in the same order, so an unmodified document round-trips
// byte-identically. There is deliberately no normalization step here — the
// canonical writer in qbedit (keys sorted, suffixes dropped) is a documented
// anti-pattern (PLAN.md §1.8), not our write policy.
func appendValue(b []byte, v Value) []byte {
	switch x := v.(type) {
	case *Compound:
		b = append(b, '{')
		if len(x.Fields) == 0 {
			b = append(b, x.Gap...)
			return append(b, '}')
		}
		for i := range x.Fields {
			f := &x.Fields[i]
			b = append(b, f.Lead...)
			b = append(b, f.KeyRaw...)
			b = append(b, f.KeyTrail...)
			b = append(b, ':')
			b = append(b, f.Infix...)
			b = appendValue(b, f.Value)
		}
		b = append(b, x.CloseTrail...)
		return append(b, '}')
	case *List:
		b = append(b, '[')
		if len(x.Items) == 0 {
			b = append(b, x.Gap...)
			return append(b, ']')
		}
		for i := range x.Items {
			it := &x.Items[i]
			b = append(b, it.Lead...)
			b = appendValue(b, it.Value)
		}
		b = append(b, x.CloseTrail...)
		return append(b, ']')
	case *Scalar:
		return append(b, x.Raw...)
	default:
		// Unreachable: Value has exactly three implementations.
		return b
	}
}

// Canonical scalar constructors for content that is created or edited rather
// than parsed. They use the forms FTB Quests itself writes: double quotes,
// lowercase suffixes, `true`/`false`.

// NewString returns a quoted, escaped string scalar.
func NewString(s string) Scalar {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return Scalar{Kind: KindString, Raw: b.String(), text: s}
}

// NewLong returns a long scalar (suffix L).
func NewLong(v int64) Scalar {
	return Scalar{Kind: KindLong, Raw: strconv.FormatInt(v, 10) + "L"}
}

// NewInt returns an int scalar.
func NewInt(v int) Scalar {
	return Scalar{Kind: KindInt, Raw: strconv.Itoa(v)}
}

// NewBool returns a true/false scalar.
func NewBool(v bool) Scalar {
	if v {
		return Scalar{Kind: KindBool, Raw: "true"}
	}
	return Scalar{Kind: KindBool, Raw: "false"}
}

// NewDouble returns a double scalar (suffix d). The value keeps a decimal
// point, matching how FTB writes coordinates (`0.0d`, `-0.75d`).
func NewDouble(f float64) Scalar {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return Scalar{Kind: KindDouble, Raw: s + "d"}
}

// NewFloat returns a float scalar (suffix f), as FTB writes reward-table
// entry weights (`weight: 15.0f`).
func NewFloat(f float64) Scalar {
	s := strconv.FormatFloat(f, 'g', -1, 32)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return Scalar{Kind: KindFloat, Raw: s + "f"}
}
