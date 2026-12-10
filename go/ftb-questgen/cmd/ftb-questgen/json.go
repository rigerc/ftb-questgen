package main

// Shared JSON output helpers for the M8 subcommands (--json everywhere):
// machine-readable output marshals the report/record structs directly, so
// the key order is the struct field order and every slice is sorted by
// construction (PLAN.md M8 row).

import (
	"bytes"
	"encoding/json"
	"os"
)

// exitCodeFn is the status-only exit (no message — the report already told
// the user why); indirect so CLI tests can observe the exit code like
// exitfFn.
var exitCodeFn = os.Exit

// jsonMarshalIndent renders v with two-space indent and a trailing
// newline (json.Encoder adds it), no HTML escaping of <, >, & (report
// strings carry ids and paths, not web content), so a golden diff stays
// byte-stable.
func jsonMarshalIndent(v any) (string, error) {
	buf := &bytes.Buffer{}
	enc := json.NewEncoder(buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return buf.String(), nil
}
