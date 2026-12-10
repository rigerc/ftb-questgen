// Package schema is the single source of truth for FTB Quests task and
// reward types inside this tool: the registry of types, their required and
// optional fields, and each field's value shape (PLAN.md §5, §10 "Schema
// conformance").
//
// The registry mirrors the pinned reference
// `skill/references/tasks-and-rewards.md`, which is copied into
// `testdata/references/tasks-and-rewards.md` with a pin comment — a test
// (reference_test.go) parses that copy and fails when the registry drifts
// from it, in either direction. Where the reference and the current format
// disagree, the disagreement is recorded on the field (see checkmark's
// `title`, and the missing `task.<id>.title` lang path in PLAN.md §1.3).
//
// Shapes name the SNBT form a field serialises to; the mapping to concrete
// scalars lives in internal/spec (decode) and internal/emit (write). Tasks
// and rewards keep their `type` field unprefixed (`"item"`, never
// `"ftbquests:item"`) — the reference's IMPORTANT note, and gates R5
// enforces it on finished books.
//
// Pass-through fields (fields any object of a kind may carry regardless of
// type, listed by PassThrough) are part of the model too: a spec's `auto`
// and `team_reward` on rewards pass through unchanged (PLAN.md §8 Reward
// assignment).
package schema

import "fmt"

// Kind discriminates the two registry halves.
type Kind string

const (
	KindTask   Kind = "task"
	KindReward Kind = "reward"
)

// Shape names the SNBT form one field's value serialises to. The names are
// the model's own vocabulary; internal/spec validates a decoded JSON value
// against them, internal/emit writes them.
type Shape string

const (
	// ShapeString is a quoted string scalar.
	ShapeString Shape = "string"
	// ShapeLong is an integer that serialises with the long suffix
	// (`value: 10L`) — the reference's `count` (long), `value` (long),
	// `radius` (long), `amount` (long) fields.
	ShapeLong Shape = "long"
	// ShapeInt is a plain integer scalar (no suffix) — reward `count: 16`,
	// `xp: 500`, `permission_level: 2`.
	ShapeInt Shape = "int"
	// ShapeFloat is a float scalar with the f suffix (`weight: 15.0f`).
	ShapeFloat Shape = "float"
	// ShapeBool is true/false.
	ShapeBool Shape = "bool"
	// ShapeItem is the object form: `{ id: "minecraft:x", count: 1 }` —
	// `id` required, `count` optional. (The reference's item-object shape;
	// `components` is a valid optional field of the SNBT form but is not
	// modelled yet — see registry.go's item entry note.)
	ShapeItem Shape = "item"
	// ShapeItemRef is item-by-id in either form: a plain string
	// (`"minecraft:diamond"`) or the object form of ShapeItem. Used where
	// the spec authors item rewards (`item:` on reward type item).
	ShapeItemRef Shape = "itemref"
	// ShapeTriple is a three-number position (`position: [100, 64, -200]`).
	ShapeTriple Shape = "triple"
	// ShapeTable is a named spec table reference — a spec-level field the
	// emitter resolves to a `table_id` long (PLAN.md §8 table interlock).
	// It has no SNBT form of its own.
	ShapeTable Shape = "table"
)

// Field is one field of one type: its name, its shape, and whether a spec
// object must carry it.
type Field struct {
	Name     string
	Shape    Shape
	Required bool
}

// Type is one registered task or reward type.
type Type struct {
	Kind   Kind
	Name   string // the SNBT `type` value (unprefixed)
	Fields []Field
}

// Field returns the type's field with the given name.
func (t Type) Field(name string) (Field, bool) {
	for _, f := range t.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return Field{}, false
}

// Lookup returns the registered type of the given kind and name.
func Lookup(kind Kind, name string) (Type, bool) {
	for _, t := range registry {
		if t.Kind == kind && t.Name == name {
			return t, true
		}
	}
	return Type{}, false
}

// Tasks returns the registered task types in registry order.
func Tasks() []Type { return ofKind(KindTask) }

// Rewards returns the registered reward types in registry order.
func Rewards() []Type { return ofKind(KindReward) }

func ofKind(kind Kind) []Type {
	var out []Type
	for _, t := range registry {
		if t.Kind == kind {
			out = append(out, t)
		}
	}
	return out
}

// PassThrough returns the fields any object of the given kind may carry
// regardless of its type (PLAN.md §8: "`team_reward` and `auto`
// (`disabled|enabled|invisible`) pass through on every type"). Task objects
// have no pass-through fields; the empty slice says so.
func PassThrough(kind Kind) []Field {
	switch kind {
	case KindReward:
		return []Field{
			{Name: "auto", Shape: ShapeString}, // disabled|enabled|invisible
			{Name: "team_reward", Shape: ShapeBool},
		}
	default:
		return nil
	}
}

// AutoMode checks the `auto` pass-through enum.
func AutoMode(v string) error {
	switch v {
	case "disabled", "enabled", "invisible":
		return nil
	}
	return fmt.Errorf("auto must be one of disabled|enabled|invisible, got %q", v)
}
