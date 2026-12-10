package schema

// Per-target dispatch (QUESTLOG-PLAN.md §1 "Schema registry", §2, Q2).
//
// The FTB registry and its accessors (Lookup, Tasks, Rewards, PassThrough)
// stay exactly as they were: every FTB gate and test keeps seeing the same
// slice. This file adds the target marker and the two entry points the spec
// layer uses to resolve a type against the registry belonging to a spec's
// target. FTB remains the zero/default target, so callers that predate
// Questlog are unaffected.

// Target names one emission target.
type Target string

const (
	// TargetFTB is FTB Quests — the original and default target.
	TargetFTB Target = "ftb"
	// TargetQuestlog is Questlog (Infernal Studios) — the JSON target from
	// QUESTLOG-PLAN.md.
	TargetQuestlog Target = "questlog"
)

// Valid reports whether the target is one this package knows.
func (t Target) Valid() bool {
	return t == TargetFTB || t == TargetQuestlog
}

// Registry returns the registered types for one target and kind, in registry
// order. The FTB target exposes its existing KindTask/KindReward slice; the
// Questlog target exposes KindObjective and KindReward from questlog.go.
// Unknown target/kind pairs return an empty slice — lookups, not Registry,
// are where a miss becomes an error.
func Registry(target Target, kind Kind) []Type {
	if target == TargetQuestlog {
		return qlOfKind(kind)
	}
	return ofKind(kind)
}

// LookupFor resolves a type against one target's registry. It is the
// target-dispatched form of Lookup (which stays FTB-only, byte-for-byte).
func LookupFor(target Target, kind Kind, name string) (Type, bool) {
	if target == TargetQuestlog {
		return LookupQuestlog(kind, name)
	}
	return Lookup(kind, name)
}
