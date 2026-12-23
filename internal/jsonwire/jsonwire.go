// Package jsonwire provides strict, reflection-free JSON parsing and encoding
// for head.json and the browser worker wire protocol, keeping encoding/json and
// reflect out of the WebAssembly query core.
package jsonwire

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

const hexDigits = "0123456789abcdef"

// AppendString appends a JSON-quoted UTF-8 string with HTML-safe escaping matching encoding/json.
func AppendString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b >= 0x20 && b != '\\' && b != '"' && b != '<' && b != '>' && b != '&' {
				i++
				continue
			}
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			switch b {
			case '\\', '"':
				dst = append(dst, '\\', b)
			case '\b':
				dst = append(dst, '\\', 'b')
			case '\f':
				dst = append(dst, '\\', 'f')
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0xf])
			}
			i++
			start = i
			continue
		}
		r, width := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && width == 1 {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, `\ufffd`...)
			i += width
			start = i
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, '\\', 'u', '2', '0', '2', hexDigits[r&0xf])
			i += width
			start = i
			continue
		}
		i += width
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	return append(dst, '"')
}

// AppendFloat appends a finite float64 formatted identically to encoding/json.
func AppendFloat(dst []byte, f float64) ([]byte, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return dst, errors.New("unsupported float value")
	}
	if !math.Signbit(f) && f <= float64(1<<31-1) {
		if u := uint32(f); float64(u) == f {
			return strconv.AppendUint(dst, uint64(u), 10), nil
		}
		if f2 := f * 2; float64(uint32(f2)) == f2 {
			u2 := uint32(f2)
			dst = strconv.AppendUint(dst, uint64(u2>>1), 10)
			return append(dst, '.', '5'), nil
		}
	}
	abs := math.Abs(f)
	verb := byte('f')
	if abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		verb = 'e'
	}
	b := strconv.AppendFloat(dst, f, verb, -1, 64)
	if verb == 'e' {
		// Clean exponent "+0" / "-0" padding to match encoding/json.
		n := len(b)
		if n >= 4 && b[n-4] == 'e' && (b[n-3] == '-' || b[n-3] == '+') && b[n-2] == '0' {
			b[n-2] = b[n-1]
			b = b[:n-1]
		}
	}
	return b, nil
}

// SortedKeys returns sorted keys of m for deterministic JSON object output.
func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Parser scans strict RFC 8259 JSON tokens without reflection.
type Parser struct {
	data []byte
	pos  int
}

func NewParser(data []byte) *Parser {
	return &Parser{data: data}
}

func isWS(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func (p *Parser) skipWS() {
	for p.pos < len(p.data) && isWS(p.data[p.pos]) {
		p.pos++
	}
}

func (p *Parser) Peek() (byte, bool) {
	p.skipWS()
	if p.pos >= len(p.data) {
		return 0, false
	}
	return p.data[p.pos], true
}

func (p *Parser) EOF() error {
	p.skipWS()
	if p.pos != len(p.data) {
		return fmt.Errorf("trailing JSON data at offset %d", p.pos)
	}
	return nil
}

func (p *Parser) TryNull() bool {
	p.skipWS()
	if p.pos+4 <= len(p.data) && string(p.data[p.pos:p.pos+4]) == "null" {
		if p.pos+4 == len(p.data) || isDelim(p.data[p.pos+4]) {
			p.pos += 4
			return true
		}
	}
	return false
}

func isDelim(b byte) bool {
	return isWS(b) || b == ',' || b == '}' || b == ']'
}

func parseHex4(b []byte) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var v rune
	for i := 0; i < 4; i++ {
		c := b[i]
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= rune(c - '0')
		case c >= 'a' && c <= 'f':
			v |= rune(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			v |= rune(c - 'A' + 10)
		default:
			return 0, false
		}
	}
	return v, true
}

func (p *Parser) ReadString() (string, error) {
	p.skipWS()
	if p.pos >= len(p.data) || p.data[p.pos] != '"' {
		return "", errors.New("expected JSON string")
	}
	p.pos++
	start := p.pos
	hasEscape := false
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		if c == '"' {
			raw := p.data[start:p.pos]
			p.pos++
			if !hasEscape {
				if !utf8.Valid(raw) {
					return "", errors.New("invalid UTF-8 in JSON string")
				}
				return string(raw), nil
			}
			return unescapeString(raw)
		}
		if c < 0x20 {
			return "", errors.New("control character in JSON string")
		}
		if c == '\\' {
			hasEscape = true
			p.pos += 2
			if p.pos > len(p.data) {
				return "", errors.New("unterminated escape in JSON string")
			}
			continue
		}
		p.pos++
	}
	return "", errors.New("unterminated JSON string")
}

func unescapeString(raw []byte) (string, error) {
	if !utf8.Valid(raw) {
		return "", errors.New("invalid UTF-8 in JSON string")
	}
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); {
		c := raw[i]
		if c != '\\' {
			out = append(out, c)
			i++
			continue
		}
		if i+1 >= len(raw) {
			return "", errors.New("truncated escape")
		}
		esc := raw[i+1]
		i += 2
		switch esc {
		case '"', '\\', '/':
			out = append(out, esc)
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			r1, ok := parseHex4(raw[i:])
			if !ok {
				return "", errors.New("invalid \\u escape")
			}
			i += 4
			if utf16.IsSurrogate(r1) {
				if i+6 <= len(raw) && raw[i] == '\\' && raw[i+1] == 'u' {
					if r2, ok2 := parseHex4(raw[i+2:]); ok2 {
						dec := utf16.DecodeRune(r1, r2)
						if dec != utf8.RuneError {
							out = utf8.AppendRune(out, dec)
							i += 6
							continue
						}
					}
				}
				out = utf8.AppendRune(out, utf8.RuneError)
				continue
			}
			out = utf8.AppendRune(out, r1)
		default:
			return "", errors.New("invalid escape character")
		}
	}
	return string(out), nil
}

func (p *Parser) ReadBool() (bool, error) {
	p.skipWS()
	if p.pos+4 <= len(p.data) && string(p.data[p.pos:p.pos+4]) == "true" && (p.pos+4 == len(p.data) || isDelim(p.data[p.pos+4])) {
		p.pos += 4
		return true, nil
	}
	if p.pos+5 <= len(p.data) && string(p.data[p.pos:p.pos+5]) == "false" && (p.pos+5 == len(p.data) || isDelim(p.data[p.pos+5])) {
		p.pos += 5
		return false, nil
	}
	return false, errors.New("expected JSON boolean")
}

func (p *Parser) readNumberToken() (string, error) {
	p.skipWS()
	start := p.pos
	if p.pos < len(p.data) && p.data[p.pos] == '-' {
		p.pos++
	}
	digitsStart := p.pos
	if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
		return "", errors.New("expected JSON number")
	}
	if p.data[p.pos] == '0' {
		p.pos++
		if p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			return "", errors.New("leading zero in JSON number")
		}
	} else {
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	}
	_ = digitsStart
	if p.pos < len(p.data) && p.data[p.pos] == '.' {
		p.pos++
		if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
			return "", errors.New("malformed JSON fraction")
		}
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	}
	if p.pos < len(p.data) && (p.data[p.pos] == 'e' || p.data[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.data) && (p.data[p.pos] == '+' || p.data[p.pos] == '-') {
			p.pos++
		}
		if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
			return "", errors.New("malformed JSON exponent")
		}
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	}
	if p.pos < len(p.data) && !isDelim(p.data[p.pos]) {
		return "", errors.New("invalid JSON number delimiter")
	}
	return string(p.data[start:p.pos]), nil
}

// ReadUint32 reads an exact unsigned integer without fractional or exponent parts.
func (p *Parser) ReadUint32() (uint32, error) {
	tok, err := p.readNumberToken()
	if err != nil {
		return 0, err
	}
	for i := 0; i < len(tok); i++ {
		if tok[i] < '0' || tok[i] > '9' {
			return 0, errors.New("expected unsigned integer")
		}
	}
	v, err := strconv.ParseUint(tok, 10, 32)
	if err != nil {
		return 0, err
	}
	return uint32(v), nil
}

func (p *Parser) ReadUint8() (uint8, error) {
	v, err := p.ReadUint32()
	if err != nil || v > 255 {
		return 0, errors.New("expected uint8")
	}
	return uint8(v), nil
}

func (p *Parser) ReadInt() (int, error) {
	tok, err := p.readNumberToken()
	if err != nil {
		return 0, err
	}
	for i := 0; i < len(tok); i++ {
		if i == 0 && tok[i] == '-' {
			continue
		}
		if tok[i] < '0' || tok[i] > '9' {
			return 0, errors.New("expected integer")
		}
	}
	v, err := strconv.ParseInt(tok, 10, strconv.IntSize)
	if err != nil {
		return 0, err
	}
	return int(v), nil
}

func (p *Parser) ReadFloat64() (float64, error) {
	tok, err := p.readNumberToken()
	if err != nil {
		return 0, err
	}
	v, err := strconv.ParseFloat(tok, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("invalid JSON float")
	}
	return v, nil
}

func (p *Parser) ReadObject(visit func(key string) error) error {
	p.skipWS()
	if p.pos >= len(p.data) || p.data[p.pos] != '{' {
		return errors.New("expected JSON object")
	}
	p.pos++
	p.skipWS()
	if p.pos < len(p.data) && p.data[p.pos] == '}' {
		p.pos++
		return nil
	}
	for {
		key, err := p.ReadString()
		if err != nil {
			return err
		}
		p.skipWS()
		if p.pos >= len(p.data) || p.data[p.pos] != ':' {
			return errors.New("expected ':' after object key")
		}
		p.pos++
		if err := visit(key); err != nil {
			return err
		}
		p.skipWS()
		if p.pos >= len(p.data) {
			return errors.New("unterminated JSON object")
		}
		if p.data[p.pos] == '}' {
			p.pos++
			return nil
		}
		if p.data[p.pos] != ',' {
			return errors.New("expected ',' or '}' in JSON object")
		}
		p.pos++
	}
}

func (p *Parser) ReadArray(visit func() error) error {
	p.skipWS()
	if p.pos >= len(p.data) || p.data[p.pos] != '[' {
		return errors.New("expected JSON array")
	}
	p.pos++
	p.skipWS()
	if p.pos < len(p.data) && p.data[p.pos] == ']' {
		p.pos++
		return nil
	}
	for {
		if err := visit(); err != nil {
			return err
		}
		p.skipWS()
		if p.pos >= len(p.data) {
			return errors.New("unterminated JSON array")
		}
		if p.data[p.pos] == ']' {
			p.pos++
			return nil
		}
		if p.data[p.pos] != ',' {
			return errors.New("expected ',' or ']' in JSON array")
		}
		p.pos++
	}
}

// SkipValue skips one valid JSON value for unknown optional fields.
func (p *Parser) SkipValue() error {
	b, ok := p.Peek()
	if !ok {
		return errors.New("unexpected EOF")
	}
	switch b {
	case '"':
		_, err := p.ReadString()
		return err
	case '{':
		return p.ReadObject(func(string) error { return p.SkipValue() })
	case '[':
		return p.ReadArray(func() error { return p.SkipValue() })
	case 't', 'f':
		_, err := p.ReadBool()
		return err
	case 'n':
		if p.TryNull() {
			return nil
		}
		return errors.New("invalid JSON literal")
	default:
		_, err := p.readNumberToken()
		return err
	}
}

// ReadRawValue captures the exact byte slice of one valid JSON value.
func (p *Parser) ReadRawValue() ([]byte, error) {
	p.skipWS()
	start := p.pos
	if err := p.SkipValue(); err != nil {
		return nil, err
	}
	return p.data[start:p.pos], nil
}
