package snbt

// The canonical write style — the "touched files" regime of PLAN.md §6.2.
// It mirrors the FUQ canonical writer (vendored tools/snbt.py::dumps, the
// reference the plan names) with two documented deltas:
//
//   - inline primitive lists join with a single space, not ", " — that is
//     what FTB Quests itself writes (`dependencies: ["ABC…" "DEF…"]`, the
//     donor/host fixtures), so the game's first in-game edit produces no
//     whole-file diff either way, and a comma-less form can never trip the
//     R7 comma-line rule;
//   - scalars keep the exact text the constructors produced (FTB-style
//     suffixes: 10L, 15.0f, 0.0d, true) rather than re-rendering numbers.
//
// The form: tab indentation, keys sorted alphabetically (what FTB
// re-serializes to on in-game edit, so a touched file converges instead of
// churning), newline-separated members, empty containers as `{ }` / `[ ]`,
// primitive-only lists inline when they fit in 96 characters, LF newlines
// and one final newline. Dump is for NEW or edited content only — parsed
// documents re-emit through File.Bytes, which preserves their own trivia
// byte-identically; the two regimes never mix (§6.2).

import (
	"fmt"
	"regexp"
	"strings"
)

// InlineListLimit is the FUQ writer's inline threshold for primitive-only
// lists; longer lists go multi-line.
const InlineListLimit = 96

// bareKey matches the keys that may be written unquoted (lang keys and
// field names are all bare; anything odder is quoted, which is always
// safe).
var bareKey = regexp.MustCompile(`^[A-Za-z0-9_.+\-]+$`)

// Dump renders a value tree in the canonical write style, with a trailing
// newline. It ignores any stored trivia (Lead/Gap/CloseTrail) and renders
// purely from keys and values.
func Dump(root Value) []byte {
	var b strings.Builder
	b.WriteString(dumpValue(root, 0))
	b.WriteString("\n")
	return []byte(b.String())
}

func dumpValue(v Value, depth int) string {
	pad := strings.Repeat("\t", depth)
	inner := strings.Repeat("\t", depth+1)

	switch x := v.(type) {
	case *Scalar:
		return x.Raw
	case *Compound:
		if len(x.Fields) == 0 {
			return "{ }"
		}
		fields := make([]Field, len(x.Fields))
		copy(fields, x.Fields)
		sortFieldsByKey(fields)
		var lines []string
		for i := range fields {
			lines = append(lines, fmt.Sprintf("%s%s: %s", inner, renderKey(fields[i].Key), dumpValue(fields[i].Value, depth+1)))
		}
		return "{\n" + strings.Join(lines, "\n") + "\n" + pad + "}"
	case *List:
		if len(x.Items) == 0 {
			return "[ ]"
		}
		// FTB writes primitive-only arrays inline; matching it avoids a
		// spurious diff on the first in-game edit (FUQ snbt.py's rule).
		allPrimitive := true
		inlineLen := 1 // [ … ]
		for i := range x.Items {
			s, ok := x.Items[i].Value.(*Scalar)
			if !ok {
				allPrimitive = false
				break
			}
			inlineLen += len(s.Raw) + 1
		}
		if allPrimitive && inlineLen <= InlineListLimit {
			parts := make([]string, len(x.Items))
			for i := range x.Items {
				parts[i] = x.Items[i].Value.(*Scalar).Raw
			}
			return "[" + strings.Join(parts, " ") + "]"
		}
		var lines []string
		for i := range x.Items {
			lines = append(lines, fmt.Sprintf("%s%s", inner, dumpValue(x.Items[i].Value, depth+1)))
		}
		return "[\n" + strings.Join(lines, "\n") + "\n" + pad + "]"
	default:
		// Unreachable: Value has exactly three implementations.
		return ""
	}
}

// renderKey writes a key unquoted when it is bare-safe, quoted otherwise.
func renderKey(key string) string {
	if bareKey.MatchString(key) {
		return key
	}
	return string(NewString(key).Raw)
}

func sortFieldsByKey(fields []Field) {
	// Insertion sort with byte-order compare: field counts here are small
	// and the sort must be stable and deterministic (AGENTS.md #5).
	for i := 1; i < len(fields); i++ {
		for j := i; j > 0 && fields[j].Key < fields[j-1].Key; j-- {
			fields[j], fields[j-1] = fields[j-1], fields[j]
		}
	}
}
