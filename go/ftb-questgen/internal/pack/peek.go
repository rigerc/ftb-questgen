package pack

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// peekTop returns the token that begins the value of a top-level key in a
// JSON object document.
//
// It is deliberately lenient, and that leniency is load-bearing: detection
// claims a format from the manifest's identifying field, so the peek must
// find that field even when the rest of the document is truncated or
// damaged after it. A manifest that claims on the peek but then fails the
// strict whole-file read is exactly the "detected but unreadable" case that
// Scan must report as an error instead of silently succeeding with an empty
// result.
//
// The peek streams tokens and stops as soon as the key is found, so nothing
// after the identifying field is parsed. A document that is invalid before
// the key, a non-object root, or a key whose value cannot be tokenized is
// simply "not found" — a manifest that never claims.
func peekTop(data []byte, key string) (json.Token, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	t, err := dec.Token()
	if err != nil {
		return nil, false
	}
	if d, isDelim := t.(json.Delim); !isDelim || d != '{' {
		return nil, false
	}
	for dec.More() {
		kt, err := dec.Token() // object key; always a string in valid JSON
		if err != nil {
			return nil, false
		}
		name, isString := kt.(string)
		if !isString {
			return nil, false
		}
		if name == key {
			v, err := dec.Token()
			if err != nil {
				return nil, false
			}
			return v, true
		}
		if err := skipValue(dec); err != nil {
			return nil, false
		}
	}
	return nil, false
}

// skipValue consumes one JSON value whose first token has not been read
// yet. Scalars are one token; arrays and objects nest, so a delimiter stack
// is kept (an object can contain arrays and vice versa, so a single
// open/close pair is not enough).
func skipValue(dec *json.Decoder) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	d, isDelim := t.(json.Delim)
	if !isDelim {
		return nil // scalar: already consumed
	}
	stack := []json.Delim{d}
	for len(stack) > 0 {
		t, err = dec.Token()
		if err != nil {
			return err
		}
		d, isDelim = t.(json.Delim)
		if !isDelim {
			continue
		}
		switch d {
		case '{', '[':
			stack = append(stack, d)
		default: // '}' or ']'
			open := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if (open == '{' && d != '}') || (open == '[' && d != ']') {
				return fmt.Errorf("mismatched JSON delimiters %c/%c", open, d)
			}
		}
	}
	return nil
}

// peekString reports whether a top-level string key has exactly the given
// value, and returns the string value found (for rejection reasons).
func peekString(data []byte, key, want string) (got string, ok bool) {
	t, found := peekTop(data, key)
	if !found {
		return "", false
	}
	s, isString := t.(string)
	if !isString {
		return "", false
	}
	if s != want {
		return s, false
	}
	return s, true
}

// peekIsArray reports whether a top-level key's value starts with '['.
func peekIsArray(data []byte, key string) bool {
	t, found := peekTop(data, key)
	if !found {
		return false
	}
	d, isDelim := t.(json.Delim)
	return isDelim && d == '['
}

// peekIsObject reports whether a top-level key's value starts with '{'.
func peekIsObject(data []byte, key string) bool {
	t, found := peekTop(data, key)
	if !found {
		return false
	}
	d, isDelim := t.(json.Delim)
	return isDelim && d == '{'
}
