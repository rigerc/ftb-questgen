package main

// Flags-after-positional support: the documented command forms put the
// positional argument first (`spec check <spec.json> --mods DIR`,
// `pack manifest build <mods> -o items.json`), but stdlib flag parsing
// stops at the first non-flag argument. splitFlagsAndPositional
// pre-passes the argument list: known value-flags consume their value,
// everything else keeps its order for fs.Parse.

import "strings"

// valueFlags are the M7 commands' flags that take a value; a boolean
// flag (--json-ready) does not.
var m7ValueFlags = map[string]bool{
	"items":  true,
	"mods":   true,
	"o":      true,
	"target": true, // spec check's target selector (QUESTLOG-PLAN.md §6 Q2)
}

func splitFlagsAndPositional(args []string) (flags, positional []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			flags = append(flags, args[i:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			if m7ValueFlags[strings.TrimLeft(a, "-")] {
				if i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
			continue
		}
		positional = append(positional, a)
	}
	return flags, positional
}
