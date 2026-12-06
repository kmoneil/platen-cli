package request

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// WithTest is a template directory's platen.json with its `test` set to
// test: every other key as it was and where it was, `test` in its place
// or last, laid out as unpack writes the file. config is the file as it
// is, or nil for none.
func WithTest(config, test []byte) ([]byte, error) {
	if len(bytes.TrimSpace(config)) == 0 {
		config = []byte("{}")
	}
	config = bytes.TrimPrefix(config, bom)
	dec := json.NewDecoder(bytes.NewReader(config))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("platen.json is not a JSON object")
	}
	var out bytes.Buffer
	n := 0
	put := func(key string, raw []byte) {
		if n > 0 {
			out.WriteByte(',')
		}
		name, _ := json.Marshal(key)
		out.Write(name)
		out.WriteByte(':')
		out.Write(raw)
		n++
	}
	out.WriteByte('{')
	placed := false
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return nil, errors.New("platen.json is not a JSON object")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		switch {
		case key != "test":
			put(key, raw)
		case !placed:
			put(key, test)
			placed = true
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, errors.New("platen.json is not a JSON object")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("platen.json has more after its object")
	}
	if !placed {
		put("test", test)
	}
	out.WriteByte('}')
	return indented(out.Bytes()), nil
}
