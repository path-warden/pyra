// Package strictjson decodes a JSON document that a caller outside Pyra
// writes, such as an analyzer-facts document or a require payload, against an
// exact shape. encoding/json alone matches keys without regard to case, keeps
// the last of two equal keys, and ignores data after the document; a
// document that relies on any of these is refused here
// (OKF-GRGF6NN9NVWE REQ-1203, REQ-1304).
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Kind is the JSON type of a value.
type Kind int

const (
	Object Kind = iota
	Array
	String
	Number
	Bool
)

// Shape describes one JSON value: an object with exactly the keys in Fields,
// of which Required must be present, an array of Elem, a string, a number,
// or a boolean. null is never accepted.
type Shape struct {
	Kind     Kind
	Fields   map[string]*Shape
	Required []string
	Elem     *Shape
}

// Decode checks data against s, names the value root in errors, and then
// decodes it into v with unknown fields disallowed. Keys must match exactly,
// none may repeat, every required key must be present, each value must have
// its type, and nothing may follow the document.
func Decode(data []byte, s *Shape, root string, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := check(dec, s, root); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("data after the document")
	}
	typed := json.NewDecoder(bytes.NewReader(data))
	typed.DisallowUnknownFields()
	return typed.Decode(v)
}

// check reads one value from dec and checks it against s. at names the value
// in errors.
func check(dec *json.Decoder, s *Shape, at string) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%s: %w", at, err)
	}
	switch s.Kind {
	case Object:
		if d, ok := tok.(json.Delim); !ok || d != '{' {
			return fmt.Errorf("%s: want an object", at)
		}
		seen := map[string]bool{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			key, _ := kt.(string)
			field, ok := s.Fields[key]
			switch {
			case !ok:
				return fmt.Errorf("%s: unknown field %q", at, key)
			case seen[key]:
				return fmt.Errorf("%s: field %q appears twice", at, key)
			}
			seen[key] = true
			if err := check(dec, field, at+"."+key); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		for _, r := range s.Required {
			if !seen[r] {
				return fmt.Errorf("%s: missing field %q", at, r)
			}
		}
	case Array:
		if d, ok := tok.(json.Delim); !ok || d != '[' {
			return fmt.Errorf("%s: want an array", at)
		}
		for i := 0; dec.More(); i++ {
			if err := check(dec, s.Elem, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
	case String:
		if _, ok := tok.(string); !ok {
			return fmt.Errorf("%s: want a string", at)
		}
	case Number:
		if _, ok := tok.(json.Number); !ok {
			return fmt.Errorf("%s: want a number", at)
		}
	case Bool:
		if _, ok := tok.(bool); !ok {
			return fmt.Errorf("%s: want true or false", at)
		}
	}
	return nil
}
