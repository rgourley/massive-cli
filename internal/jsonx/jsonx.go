// Package jsonx decodes JSON into values that keep the key order of objects
// and the exact text of numbers. The CLI prints API responses back out, so the
// output keeps the field order of the API and does not round large integers.
//
// A decoded value is one of: nil, bool, string, json.Number, []any, *Object.
package jsonx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Object is a JSON object with its keys in document order.
type Object struct {
	keys   []string
	values map[string]any
}

// NewObject returns an empty object.
func NewObject() *Object {
	return &Object{values: map[string]any{}}
}

// Keys returns the keys in order.
func (o *Object) Keys() []string { return o.keys }

// Len returns the number of keys.
func (o *Object) Len() int { return len(o.keys) }

// Get returns the value of key and whether the key exists.
func (o *Object) Get(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.values[key]
	return v, ok
}

// Value returns the value of key, or nil when the key is absent.
func (o *Object) Value(key string) any {
	v, _ := o.Get(key)
	return v
}

// Has reports whether the object holds key.
func (o *Object) Has(key string) bool {
	_, ok := o.Get(key)
	return ok
}

// Set sets key to value. A new key goes to the end.
func (o *Object) Set(key string, value any) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

// Delete removes key.
func (o *Object) Delete(key string) {
	if _, ok := o.values[key]; !ok {
		return
	}
	delete(o.values, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

// Copy returns a shallow copy.
func (o *Object) Copy() *Object {
	out := &Object{keys: append([]string(nil), o.keys...), values: make(map[string]any, len(o.values))}
	for k, v := range o.values {
		out.values[k] = v
	}
	return out
}

// MarshalJSON writes the keys in order. It does not escape HTML characters.
func (o *Object) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		if err := encodeCompact(&buf, k); err != nil {
			return nil, err
		}
		buf.WriteByte(':')
		if err := encodeCompact(&buf, o.values[k]); err != nil {
			return nil, err
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func encodeCompact(buf *bytes.Buffer, v any) error {
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	buf.Truncate(buf.Len() - 1) // Encode adds a newline
	return nil
}

// Decode reads one JSON value.
func Decode(r io.Reader) (any, error) {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("extra data after the JSON value")
	}
	return v, nil
}

// DecodeBytes reads one JSON value from data.
func DecodeBytes(data []byte) (any, error) {
	return Decode(bytes.NewReader(data))
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := NewObject()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, fmt.Errorf("object key is not a string")
				}
				val, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				obj.Set(key, val)
			}
			_, err := dec.Token()
			return obj, err
		case '[':
			arr := []any{}
			for dec.More() {
				val, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, val)
			}
			_, err := dec.Token()
			return arr, err
		}
		return nil, fmt.Errorf("unexpected delimiter %v", t)
	default:
		return t, nil
	}
}

// Marshal returns v as JSON in the layout of Python's json.dumps, so the output
// of this CLI matches the Python CLI byte for byte. With indent 0 the items are
// on one line with ", " and ": " between them. With indent > 0 each item is on
// its own line. Non-ASCII text and HTML characters are not escaped. A number
// with a fraction or an exponent prints the way Python prints a float.
func Marshal(v any, indent int) (string, error) {
	var buf bytes.Buffer
	if err := write(&buf, v, indent, 0); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func write(buf *bytes.Buffer, v any, indent, level int) error {
	open := func(c byte, n int) {
		buf.WriteByte(c)
		if indent > 0 && n > 0 {
			buf.WriteByte('\n')
			buf.WriteString(strings.Repeat(" ", indent*(level+1)))
		}
	}
	sep := func() {
		if indent > 0 {
			buf.WriteString(",\n" + strings.Repeat(" ", indent*(level+1)))
		} else {
			buf.WriteString(", ")
		}
	}
	shut := func(c byte, n int) {
		if indent > 0 && n > 0 {
			buf.WriteString("\n" + strings.Repeat(" ", indent*level))
		}
		buf.WriteByte(c)
	}
	switch t := v.(type) {
	case *Object:
		open('{', t.Len())
		for i, k := range t.keys {
			if i > 0 {
				sep()
			}
			if err := encodeCompact(buf, k); err != nil {
				return err
			}
			buf.WriteString(": ")
			if err := write(buf, t.values[k], indent, level+1); err != nil {
				return err
			}
		}
		shut('}', t.Len())
	case []any:
		open('[', len(t))
		for i, item := range t {
			if i > 0 {
				sep()
			}
			if err := write(buf, item, indent, level+1); err != nil {
				return err
			}
		}
		shut(']', len(t))
	case []string:
		items := make([]any, len(t))
		for i, s := range t {
			items[i] = s
		}
		return write(buf, items, indent, level)
	case json.Number:
		buf.WriteString(PythonNumber(t))
	case float64:
		// The 'e' form always reads as a float, so 1.0 prints as 1.0, as in Python.
		buf.WriteString(PythonNumber(json.Number(strconv.FormatFloat(t, 'e', -1, 64))))
	default:
		return encodeCompact(buf, v)
	}
	return nil
}

// PythonNumber returns a JSON number the way Python's json.dumps prints it.
// An integer keeps its text. A float gets the shortest text that reads back the
// same, in fixed notation for exponents from -4 to 15 and with ".0" when it has
// no fraction, else in scientific notation.
func PythonNumber(n json.Number) string {
	text := string(n)
	if !strings.ContainsAny(text, ".eE") {
		return text
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return text
	}
	sci := strconv.FormatFloat(f, 'e', -1, 64) // e.g. 3.3543945e+07
	exp, _ := strconv.Atoi(sci[strings.IndexByte(sci, 'e')+1:])
	if exp >= -4 && exp < 16 {
		fixed := strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.ContainsAny(fixed, ".") {
			fixed += ".0"
		}
		return fixed
	}
	return sci
}

// MustMarshal is Marshal for values that the CLI built itself, which always encode.
func MustMarshal(v any, indent int) string {
	s, err := Marshal(v, indent)
	if err != nil {
		panic(err)
	}
	return s
}

// Path returns the value at a dotted path such as "day.c". It returns nil when a key is absent.
func Path(v any, dotted string) any {
	cur := v
	for _, part := range strings.Split(dotted, ".") {
		obj, ok := cur.(*Object)
		if !ok {
			return nil
		}
		cur = obj.Value(part)
	}
	return cur
}

// Float returns v as a float64. It returns false when v is not a number.
func Float(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// Int returns v as an int64 when v is an integer number.
func Int(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		i, err := strconv.ParseInt(string(n), 10, 64)
		return i, err == nil
	case int:
		return int64(n), true
	case int64:
		return n, true
	}
	return 0, false
}

// String returns v when v is a string, else "".
func String(v any) string {
	s, _ := v.(string)
	return s
}

// Objects returns the objects in v when v is an array. Other items are skipped.
func Objects(v any) []*Object {
	arr, _ := v.([]any)
	out := make([]*Object, 0, len(arr))
	for _, item := range arr {
		if obj, ok := item.(*Object); ok {
			out = append(out, obj)
		}
	}
	return out
}

// Truthy reports whether v counts as true the way Python does: not nil, false, 0, "", or empty.
func Truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case json.Number:
		f, _ := t.Float64()
		return f != 0
	case []any:
		return len(t) > 0
	case *Object:
		return t.Len() > 0
	}
	return true
}
