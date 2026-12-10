package cli

// JSON with the keys in the order they were written. Go's maps have no order,
// and both the options sent to the API and the output of --json read better
// (and compare better in tests) when they keep theirs.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
)

// OM is a JSON object that remembers the order of its keys.
type OM struct {
	keys []string
	vals map[string]any
}

// NewOM builds an object from key, value, key, value…
func NewOM(pairs ...any) *OM {
	m := &OM{vals: map[string]any{}}

	for i := 0; i+1 < len(pairs); i += 2 {
		m.Set(pairs[i].(string), pairs[i+1])
	}

	return m
}

// Set adds a key, or replaces its value where it already stands.
func (m *OM) Set(key string, value any) *OM {
	if _, ok := m.vals[key]; !ok {
		m.keys = append(m.keys, key)
	}

	m.vals[key] = value

	return m
}

func (m *OM) Get(key string) (any, bool) {
	if m == nil {
		return nil, false
	}

	value, ok := m.vals[key]

	return value, ok
}

func (m *OM) Has(key string) bool {
	_, ok := m.Get(key)

	return ok
}

func (m *OM) Del(key string) {
	if _, ok := m.vals[key]; !ok {
		return
	}

	delete(m.vals, key)

	for i, k := range m.keys {
		if k == key {
			m.keys = append(m.keys[:i:i], m.keys[i+1:]...)
			break
		}
	}
}

func (m *OM) Len() int {
	if m == nil {
		return 0
	}

	return len(m.keys)
}

func (m *OM) Keys() []string {
	if m == nil {
		return nil
	}

	return append([]string(nil), m.keys...)
}

// Clone copies the object, not the values inside it.
func (m *OM) Clone() *OM {
	c := NewOM()

	for _, key := range m.Keys() {
		c.Set(key, m.vals[key])
	}

	return c
}

// Str returns the value of a key when it is a string.
func (m *OM) Str(key string) (string, bool) {
	value, _ := m.Get(key)
	s, ok := value.(string)

	return s, ok
}

// Num returns the value of a key when it is a number.
func (m *OM) Num(key string) (float64, bool) {
	value, _ := m.Get(key)
	n, ok := value.(float64)

	return n, ok
}

// Obj returns the value of a key when it is an object.
func (m *OM) Obj(key string) *OM {
	value, _ := m.Get(key)
	o, _ := value.(*OM)

	return o
}

func (m *OM) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer

	buf.WriteByte('{')

	for i, key := range m.keys {
		if i > 0 {
			buf.WriteByte(',')
		}

		k, err := encodeJSON(key)

		if err != nil {
			return nil, err
		}

		v, err := encodeJSON(m.vals[key])

		if err != nil {
			return nil, err
		}

		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(v)
	}

	buf.WriteByte('}')

	return buf.Bytes(), nil
}

// encodeJSON is json.Marshal without the escaping of <, > and &, which would
// mangle the URLs we print.
func encodeJSON(value any) ([]byte, error) {
	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)

	if err := enc.Encode(value); err != nil {
		return nil, err
	}

	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// toJSON renders a value on one line.
func toJSON(value any) string {
	data, err := encodeJSON(value)

	if err != nil {
		return "null"
	}

	return string(data)
}

// prettyJSON renders a value indented by two spaces, as --json prints it.
func prettyJSON(value any) string {
	data, err := encodeJSON(value)

	if err != nil {
		return "null"
	}

	var buf bytes.Buffer

	if err := json.Indent(&buf, data, "", "  "); err != nil {
		return string(data)
	}

	return buf.String()
}

// decodeOrdered parses JSON: objects become *OM, arrays []any, numbers float64.
func decodeOrdered(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	value, err := decodeValue(dec)

	if err != nil {
		return nil, err
	}

	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected text after the JSON value")
	}

	return value, nil
}

func decodeValue(dec *json.Decoder) (any, error) {
	token, err := dec.Token()

	if err != nil {
		if err == io.EOF {
			return nil, errors.New("unexpected end of JSON input")
		}

		return nil, err
	}

	delim, isDelim := token.(json.Delim)

	if !isDelim {
		return token, nil
	}

	switch delim {
	case '{':
		object := NewOM()

		for dec.More() {
			keyToken, err := dec.Token()

			if err != nil {
				return nil, err
			}

			key, _ := keyToken.(string)
			value, err := decodeValue(dec)

			if err != nil {
				return nil, err
			}

			object.Set(key, value)
		}

		if _, err := dec.Token(); err != nil {
			return nil, err
		}

		return object, nil

	case '[':
		list := []any{}

		for dec.More() {
			value, err := decodeValue(dec)

			if err != nil {
				return nil, err
			}

			list = append(list, value)
		}

		if _, err := dec.Token(); err != nil {
			return nil, err
		}

		return list, nil
	}

	return nil, errors.New("unexpected " + delim.String())
}

// formatNumber prints a number the way JavaScript does: 8, not 8.000000.
func formatNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

// show prints a setting or flag value as text.
func show(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case float64:
		return formatNumber(v)
	case bool:
		return strconv.FormatBool(v)
	case nil:
		return ""
	}

	return toJSON(value)
}
