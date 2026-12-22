package format

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"reflect"
	"slices"
)

// The independent generic encoder remains a test oracle for unchecked fixtures
// without pulling a third-party CBOR library into go.mod.
var encMode oracleCBOREncoder

type oracleCBOREncoder struct{}

func (oracleCBOREncoder) Marshal(v any) ([]byte, error) {
	var out []byte
	out, err := appendOracleCBOR(out, reflect.ValueOf(v))
	if err != nil {
		return nil, err
	}
	return out, nil
}

func appendOracleHead(dst []byte, major byte, n uint64) []byte {
	h := major << 5
	switch {
	case n < 24:
		return append(dst, h|byte(n))
	case n <= 0xff:
		return append(dst, h|24, byte(n))
	case n <= 0xffff:
		return append(dst, h|25, byte(n>>8), byte(n))
	case n <= 0xffffffff:
		var buf [5]byte
		buf[0] = h | 26
		binary.BigEndian.PutUint32(buf[1:], uint32(n))
		return append(dst, buf[:]...)
	default:
		var buf [9]byte
		buf[0] = h | 27
		binary.BigEndian.PutUint64(buf[1:], n)
		return append(dst, buf[:]...)
	}
}

func appendOracleCBOR(dst []byte, v reflect.Value) ([]byte, error) {
	for v.IsValid() && (v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer) {
		if v.IsNil() {
			return append(dst, 0xf6), nil
		}
		v = v.Elem()
	}
	if !v.IsValid() {
		return append(dst, 0xf6), nil
	}
	switch v.Kind() {
	case reflect.Bool:
		if v.Bool() {
			return append(dst, 0xf5), nil
		}
		return append(dst, 0xf4), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return appendOracleHead(dst, 0, v.Uint()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		x := v.Int()
		if x >= 0 {
			return appendOracleHead(dst, 0, uint64(x)), nil
		}
		return appendOracleHead(dst, 1, uint64(-1-x)), nil
	case reflect.String:
		s := v.String()
		dst = appendOracleHead(dst, 3, uint64(len(s)))
		return append(dst, s...), nil
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			var b []byte
			if v.Kind() == reflect.Slice {
				b = v.Bytes()
			} else {
				b = make([]byte, v.Len())
				for i := 0; i < v.Len(); i++ {
					b[i] = byte(v.Index(i).Uint())
				}
			}
			dst = appendOracleHead(dst, 2, uint64(len(b)))
			return append(dst, b...), nil
		}
		n := v.Len()
		dst = appendOracleHead(dst, 4, uint64(n))
		for i := 0; i < n; i++ {
			var err error
			if dst, err = appendOracleCBOR(dst, v.Index(i)); err != nil {
				return nil, err
			}
		}
		return dst, nil
	case reflect.Map:
		type pair struct{ k, v []byte }
		pairs := make([]pair, 0, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			kb, err := appendOracleCBOR(nil, iter.Key())
			if err != nil {
				return nil, err
			}
			vb, err := appendOracleCBOR(nil, iter.Value())
			if err != nil {
				return nil, err
			}
			pairs = append(pairs, pair{k: kb, v: vb})
		}
		slices.SortFunc(pairs, func(a, b pair) int { return bytes.Compare(a.k, b.k) })
		dst = appendOracleHead(dst, 5, uint64(len(pairs)))
		for _, p := range pairs {
			dst = append(dst, p.k...)
			dst = append(dst, p.v...)
		}
		return dst, nil
	default:
		return nil, fmt.Errorf("oracle CBOR unsupported kind %s", v.Kind())
	}
}
