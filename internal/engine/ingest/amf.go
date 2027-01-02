package ingest

import (
	"encoding/binary"
	"errors"
	"math"
)

// AMF0, as far as RTMP's commands need it: numbers, booleans, strings,
// objects, null and arrays are read; anything else ends the message. What
// is read is bounded: the message's size, amfDepth levels, amfItems values.

const (
	amfDepth = 8
	amfItems = 256
)

var errAMF = errors.New("amf: bad or unsupported value")

type amfObject map[string]any

type amfReader struct {
	b     []byte
	items int
}

func (r *amfReader) take(n int) ([]byte, error) {
	if n < 0 || len(r.b) < n {
		return nil, errAMF
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v, nil
}

func (r *amfReader) str16() (string, error) {
	l, err := r.take(2)
	if err != nil {
		return "", err
	}
	v, err := r.take(int(binary.BigEndian.Uint16(l)))
	return string(v), err
}

// value reads one value.
func (r *amfReader) value(depth int) (any, error) {
	if r.items++; r.items > amfItems || depth > amfDepth {
		return nil, errAMF
	}
	t, err := r.take(1)
	if err != nil {
		return nil, err
	}
	switch t[0] {
	case 0x00: // number
		v, err := r.take(8)
		if err != nil {
			return nil, err
		}
		return math.Float64frombits(binary.BigEndian.Uint64(v)), nil
	case 0x01: // boolean
		v, err := r.take(1)
		if err != nil {
			return nil, err
		}
		return v[0] != 0, nil
	case 0x02: // string
		return r.str16()
	case 0x0C: // long string
		l, err := r.take(4)
		if err != nil {
			return nil, err
		}
		v, err := r.take(int(binary.BigEndian.Uint32(l) & 0x7FFFFFFF))
		return string(v), err
	case 0x03: // object
		return r.object(depth)
	case 0x08: // ECMA array: a count, then an object's body
		if _, err := r.take(4); err != nil {
			return nil, err
		}
		return r.object(depth)
	case 0x0A: // strict array
		l, err := r.take(4)
		if err != nil {
			return nil, err
		}
		n := binary.BigEndian.Uint32(l)
		if n > amfItems {
			return nil, errAMF
		}
		out := make([]any, 0, n)
		for range n {
			v, err := r.value(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case 0x05, 0x06: // null, undefined
		return nil, nil
	case 0x0B: // date: a number and a time zone
		_, err := r.take(10)
		return nil, err
	}
	return nil, errAMF
}

func (r *amfReader) object(depth int) (amfObject, error) {
	o := amfObject{}
	for {
		k, err := r.str16()
		if err != nil {
			return nil, err
		}
		if k == "" {
			end, err := r.take(1)
			if err != nil || end[0] != 0x09 {
				return nil, errAMF
			}
			return o, nil
		}
		v, err := r.value(depth + 1)
		if err != nil {
			return nil, err
		}
		o[k] = v
	}
}

// amfDecode reads the values of a command message.
func amfDecode(b []byte) ([]any, error) {
	r := &amfReader{b: b}
	var out []any
	for len(r.b) > 0 {
		v, err := r.value(0)
		if err != nil {
			return out, err
		}
		out = append(out, v)
	}
	return out, nil
}

// amfEncode writes values: float64, string, nil, and amfPairs (an object
// whose fields keep their order).
func amfEncode(vals ...any) []byte {
	var b []byte
	for _, v := range vals {
		b = amfAppend(b, v)
	}
	return b
}

type amfPairs []any // key, value, key, value …

func amfAppend(b []byte, v any) []byte {
	switch v := v.(type) {
	case float64:
		b = append(b, 0x00)
		return binary.BigEndian.AppendUint64(b, math.Float64bits(v))
	case string:
		b = append(b, 0x02)
		b = binary.BigEndian.AppendUint16(b, uint16(len(v)))
		return append(b, v...)
	case amfPairs:
		b = append(b, 0x03)
		for i := 0; i+1 < len(v); i += 2 {
			k := v[i].(string)
			b = binary.BigEndian.AppendUint16(b, uint16(len(k)))
			b = append(b, k...)
			b = amfAppend(b, v[i+1])
		}
		return append(b, 0, 0, 0x09)
	}
	return append(b, 0x05)
}
