// Package confedit edits one top-level key of the agent config (a JSON
// object) and keeps the rest of the file as it is, byte for byte: the host
// command edits its "main" block by its text (deploy/panel/iptvos), and an
// operator's layout and order stay readable after an update.
package confedit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrNotObject is a config that is not a JSON object.
var ErrNotObject = errors.New("the agent config is not a JSON object")

type span struct{ start, end int }

// keys finds the top-level keys and where their values are in conf (the
// last of a key that occurs twice, as encoding/json reads it).
func keys(conf []byte) (map[string]span, error) {
	if !json.Valid(conf) {
		return nil, ErrNotObject
	}
	dec := json.NewDecoder(bytes.NewReader(conf))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, ErrNotObject
	}
	out := map[string]span{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, ErrNotObject
		}
		k, _ := t.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, ErrNotObject
		}
		end := int(dec.InputOffset())
		out[k] = span{end - len(raw), end}
	}
	return out, nil
}

// folded refuses a key that differs from key only in case: encoding/json
// would read it into the same field, so an edit of one would not be what
// the agent reads.
func folded(ks map[string]span, key string) error {
	for k := range ks {
		if k != key && strings.EqualFold(k, key) {
			return fmt.Errorf("the agent config has both %q and %q", k, key)
		}
	}
	return nil
}

// Get is the value of key in conf (nil when it is not there).
func Get(conf []byte, key string) (json.RawMessage, error) {
	ks, err := keys(conf)
	if err != nil {
		return nil, err
	}
	if err := folded(ks, key); err != nil {
		return nil, err
	}
	s, ok := ks[key]
	if !ok {
		return nil, nil
	}
	return json.RawMessage(conf[s.start:s.end]), nil
}

// Set gives key the value val (valid JSON): in place when conf has it, else
// as the first key. Everything else stays as it is.
func Set(conf []byte, key string, val []byte) ([]byte, error) {
	if !json.Valid(val) {
		return nil, errors.New("confedit: the value is not JSON")
	}
	ks, err := keys(conf)
	if err != nil {
		return nil, err
	}
	if err := folded(ks, key); err != nil {
		return nil, err
	}
	if s, ok := ks[key]; ok {
		out := append(append([]byte{}, conf[:s.start]...), val...)
		return append(out, conf[s.end:]...), nil
	}
	name, _ := json.Marshal(key)
	i := bytes.IndexByte(conf, '{')
	rest := conf[i+1:]
	sep := ", "
	if len(ks) == 0 {
		sep = ""
	}
	out := append(append([]byte{}, conf[:i+1]...), name...)
	out = append(append(append(out, ": "...), val...), sep...)
	return append(out, rest...), nil
}
