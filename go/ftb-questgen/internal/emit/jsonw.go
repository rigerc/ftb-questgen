package emit

// Canonical JSON writer for the Questlog target (QUESTLOG-PLAN.md §6 Q3).
//
// Questlog files are plain JSON, but they must be byte-stable: the same spec
// must produce the same bytes on every run and platform (AGENTS.md #5), and
// an emitted file parsed back and written again must be byte-identical. The
// stdlib encoder cannot do this alone — a Go map loses key order — so this
// file carries a tiny ordered document model plus a 2-space, LF-only writer.
//
// Format: Gson's pretty-printing shape (2 spaces, one array element per
// line, a space after every ':'), no HTML escaping (SetEscapeHTML(false), so
// `<`, `>` and `&` are not turned into \u00xx surprises), and a trailing LF
// (explicit newline bytes, AGENTS.md #4). Parsing preserves each object's
// authored key order, so the writer is a fixed point over its own output.
//
// Key order is the caller's responsibility: the quest/chapter builders in
// questlog.go set fields in the reference document's order, and typed
// objective/reward objects put `type` first then walk the registry's field
// list. Nested raw JSON (a `choices` list, a component matcher) keeps the
// order the reviewer authored — deterministic because it comes from the
// reviewed spec bytes, not from a map.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
)

// jsonValue is one node of an ordered JSON document.
type jsonValue interface {
	appendJSON(dst []byte, indent int) []byte
}

type jsonObject struct {
	fields []jsonField
}

type jsonField struct {
	key   string
	value jsonValue
}

type jsonArray []jsonValue
type jsonString string
type jsonNumber string
type jsonBool bool
type jsonNull struct{}

func newJSONObject() *jsonObject { return &jsonObject{} }

func (o *jsonObject) set(key string, v jsonValue) *jsonObject {
	o.fields = append(o.fields, jsonField{key: key, value: v})
	return o
}

func (o *jsonObject) setString(key, s string) *jsonObject {
	return o.set(key, jsonString(s))
}

func (o *jsonObject) setInt(key string, n int64) *jsonObject {
	return o.set(key, jsonNumber(strconv.FormatInt(n, 10)))
}

func (o *jsonObject) setBool(key string, b bool) *jsonObject {
	return o.set(key, jsonBool(b))
}

func (o *jsonObject) setRaw(key string, raw json.RawMessage) error {
	v, err := parseJSONValue(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	o.set(key, v)
	return nil
}

func (o *jsonObject) appendJSON(dst []byte, indent int) []byte {
	if len(o.fields) == 0 {
		return append(dst, '{', '}')
	}
	dst = append(dst, '{', '\n')
	for i, f := range o.fields {
		dst = appendJSONIndent(dst, indent+1)
		dst = appendJSONString(dst, f.key)
		dst = append(dst, ':', ' ')
		dst = f.value.appendJSON(dst, indent+1)
		if i < len(o.fields)-1 {
			dst = append(dst, ',')
		}
		dst = append(dst, '\n')
	}
	dst = appendJSONIndent(dst, indent)
	return append(dst, '}')
}

func (a jsonArray) appendJSON(dst []byte, indent int) []byte {
	if len(a) == 0 {
		return append(dst, '[', ']')
	}
	dst = append(dst, '[', '\n')
	for i, v := range a {
		dst = appendJSONIndent(dst, indent+1)
		dst = v.appendJSON(dst, indent+1)
		if i < len(a)-1 {
			dst = append(dst, ',')
		}
		dst = append(dst, '\n')
	}
	dst = appendJSONIndent(dst, indent)
	return append(dst, ']')
}

func (s jsonString) appendJSON(dst []byte, _ int) []byte {
	return appendJSONString(dst, string(s))
}

func (n jsonNumber) appendJSON(dst []byte, _ int) []byte {
	return append(dst, string(n)...)
}

func (b jsonBool) appendJSON(dst []byte, _ int) []byte {
	if b {
		return append(dst, "true"...)
	}
	return append(dst, "false"...)
}

func (jsonNull) appendJSON(dst []byte, _ int) []byte {
	return append(dst, "null"...)
}

func appendJSONIndent(dst []byte, indent int) []byte {
	for i := 0; i < indent; i++ {
		dst = append(dst, ' ', ' ')
	}
	return dst
}

// appendJSONString quotes one string without HTML escaping. The stdlib
// encoder is used for the escaping rules themselves (it handles control
// characters and invalid UTF-8 correctly); its trailing newline is dropped.
func appendJSONString(dst []byte, s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	// bytes.Buffer writes never fail, so the encoder error cannot happen.
	_ = enc.Encode(s)
	b := buf.Bytes()
	return append(dst, b[:len(b)-1]...)
}

// encodeJSON renders one document with the canonical format and a trailing
// LF.
func encodeJSON(v jsonValue) ([]byte, error) {
	return append(v.appendJSON(nil, 0), '\n'), nil
}

// parseJSONValue decodes one JSON value while preserving object key order.
// Numbers keep their authored spelling (json.Number), so a nested raw value
// round-trips without a float/int reformat.
func parseJSONValue(data []byte) (jsonValue, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := readJSONValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("trailing JSON value")
		}
		return nil, err
	}
	return v, nil
}

func readJSONValue(dec *json.Decoder) (jsonValue, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := newJSONObject()
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := keyTok.(string)
				if !ok {
					return nil, fmt.Errorf("object key is not a string")
				}
				val, err := readJSONValue(dec)
				if err != nil {
					return nil, err
				}
				obj.set(key, val)
			}
			if _, err := dec.Token(); err != nil { // consume '}'
				return nil, err
			}
			return obj, nil
		case '[':
			var arr jsonArray
			for dec.More() {
				val, err := readJSONValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, val)
			}
			if _, err := dec.Token(); err != nil { // consume ']'
				return nil, err
			}
			return arr, nil
		default:
			return nil, fmt.Errorf("unexpected delimiter %q", t)
		}
	case string:
		return jsonString(t), nil
	case json.Number:
		return jsonNumber(t.String()), nil
	case bool:
		return jsonBool(t), nil
	case nil:
		return jsonNull{}, nil
	default:
		return nil, fmt.Errorf("unexpected JSON token %T", tok)
	}
}

// canonicalJSON re-renders data in the canonical format, preserving key
// order. The QL3 round-trip test asserts canonicalJSON(emitted) == emitted
// for every emitted file.
func canonicalJSON(data []byte) ([]byte, error) {
	v, err := parseJSONValue(data)
	if err != nil {
		return nil, err
	}
	return encodeJSON(v)
}
