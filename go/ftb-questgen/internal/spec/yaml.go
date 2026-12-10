package spec

// YAML decoding (M8 of PLAN.md §7; §5: "gopkg.in/yaml.v3 arrives in M8 and
// only for spec decoding" — the ONE dependency the rewrite takes).
//
// The YAML tree is converted to plain JSON-compatible values and then run
// through the same Decode the JSON format uses, so validation, error
// policy, the built model and the emitter's output are identical for the
// two formats by construction: a YAML spec builds byte-identically to its
// JSON twin (same module ⇒ same qids). There is no second decoder to keep
// in step — exactly the swap §6.7 planned ("the model below is
// deliberately format-neutral so that swap is a decoder change").
//
// Strictness carries over and tightens where YAML is looser:
//   - unknown keys are errors (Decode's DisallowUnknownFields path);
//   - duplicate mapping keys are errors (JSON's last-key-wins is silently
//     lossy; a spec is data, a repeated key is a mistake, not an override);
//   - mapping keys must be strings;
//   - non-integer or out-of-range numbers fail the same shape checks as
//     JSON, because the values arrive as JSON numbers.
//
// Anchors and aliases are resolved (a YAML alias names the same value its
// anchor defines); multiple documents in one file are an error (one spec
// per file); merge keys (`<<`) are not supported — the reference specs do
// not use them and a silent merge would hide what a review approved.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"

	"gopkg.in/yaml.v3"
)

// DecodeYAML parses a spec written in YAML. All decode problems are
// reported through the same error channel as Decode; unknown keys, shape
// mismatches and unknown types are the JSON decoder's messages, prefixed
// with "spec:" the same way.
func DecodeYAML(data []byte) (*Spec, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("spec: %w", err)
	}
	// One spec per file: a second document is almost certainly a paste
	// error, and silently taking the first would hide it.
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, fmt.Errorf("spec: yaml: more than one document in one spec file")
	}
	v, err := nodeToValue(&doc, map[*yaml.Node]bool{})
	if err != nil {
		return nil, fmt.Errorf("spec: %w", err)
	}
	j, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("spec: yaml: %w", err)
	}
	return Decode(j)
}

// nodeToValue converts a YAML node to a JSON-compatible value:
// map[string]any / []any / string / int64 / float64 / bool / nil.
func nodeToValue(n *yaml.Node, seen map[*yaml.Node]bool) (any, error) {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) != 1 {
			return nil, fmt.Errorf("yaml: document has %d root nodes, want one", len(n.Content))
		}
		return nodeToValue(n.Content[0], seen)
	case yaml.AliasNode:
		if n.Alias == nil {
			return nil, fmt.Errorf("yaml: unresolved alias at line %d", n.Line)
		}
		if seen[n.Alias] {
			return nil, fmt.Errorf("yaml: alias cycle at line %d", n.Line)
		}
		return nodeToValue(n.Alias, seen)
	case yaml.ScalarNode:
		return scalarValue(n)
	case yaml.MappingNode:
		if seen[n] {
			return nil, fmt.Errorf("yaml: alias cycle at line %d", n.Line)
		}
		seen[n] = true
		defer delete(seen, n)
		out := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, err := keyValue(n.Content[i])
			if err != nil {
				return nil, err
			}
			if _, dup := out[key]; dup {
				return nil, fmt.Errorf("yaml: duplicate key %q at line %d", key, n.Content[i].Line)
			}
			v, err := nodeToValue(n.Content[i+1], seen)
			if err != nil {
				return nil, err
			}
			out[key] = v
		}
		return out, nil
	case yaml.SequenceNode:
		if seen[n] {
			return nil, fmt.Errorf("yaml: alias cycle at line %d", n.Line)
		}
		seen[n] = true
		defer delete(seen, n)
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := nodeToValue(c, seen)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("yaml: unsupported node kind %v at line %d", n.Kind, n.Line)
	}
}

// scalarValue converts one scalar by its resolved tag. `!!int` keeps the
// raw text when it is not plain base-10 (the `module: 0x70` form decodes
// as the number it denotes, exactly like the JSON string form's
// parseModuleText).
func scalarValue(n *yaml.Node) (any, error) {
	switch n.Tag {
	case "!!str":
		return n.Value, nil
	case "!!bool":
		if n.Value == "true" {
			return true, nil
		}
		return false, nil
	case "!!null":
		return nil, nil
	case "!!int":
		// Base 0 accepts the "0x70"-style module form (the same rule
		// parseModuleText applies to the JSON string form) plus plain
		// decimals and negatives; anything int64 cannot hold is an error,
		// because the value arrives downstream as a JSON number.
		i, err := strconv.ParseInt(n.Value, 0, 64)
		if err != nil {
			return nil, fmt.Errorf("yaml: %q at line %d is not a supported integer", n.Value, n.Line)
		}
		return i, nil
	case "!!float":
		f, err := strconv.ParseFloat(n.Value, 64)
		if err != nil {
			return nil, fmt.Errorf("yaml: %q at line %d is not a supported number", n.Value, n.Line)
		}
		return f, nil
	default:
		return nil, fmt.Errorf("yaml: unsupported scalar tag %s at line %d (%q)", n.Tag, n.Line, n.Value)
	}
}

func keyValue(k *yaml.Node) (string, error) {
	if k.Kind != yaml.ScalarNode {
		return "", fmt.Errorf("yaml: mapping key at line %d is not a scalar string", k.Line)
	}
	switch k.Tag {
	case "!!str":
		return k.Value, nil
	case "!!int", "!!float":
		return "", fmt.Errorf("yaml: mapping key %q at line %d must be a string (quote it)", k.Value, k.Line)
	default:
		return "", fmt.Errorf("yaml: unsupported mapping key tag %s at line %d", k.Tag, k.Line)
	}
}
