package format

import (
	"encoding/hex"
	"math"
	"reflect"
	"unicode/utf8"
)

// The schema admits only unsigned integers, UTF-8 strings, digests and arrays.
// A measuring pass sizes the buffer; the writing pass fills one exact allocation.
type binaryValue interface {
	appendCBOR(*valueWriter)
	validStrings() bool
}
type valueWriter struct {
	data []byte
	n    int
	err  error
}

func (w *valueWriter) byte(b byte) {
	if w.data != nil {
		w.data[w.n] = b
	}
	w.n++
}
func (w *valueWriter) bytes(b []byte) {
	if w.data != nil {
		copy(w.data[w.n:], b)
	}
	w.n += len(b)
}
func (w *valueWriter) argument(major byte, n uint64) {
	if n < 24 {
		w.byte(major<<5 | byte(n))
		return
	}
	width, ai := 1, byte(24)
	switch {
	case n <= math.MaxUint8:
	case n <= math.MaxUint16:
		width, ai = 2, 25
	case n <= math.MaxUint32:
		width, ai = 4, 26
	default:
		width, ai = 8, 27
	}
	w.byte(major<<5 | ai)
	for i := width - 1; i >= 0; i-- {
		w.byte(byte(n >> uint(i*8)))
	}
}
func (w *valueWriter) uint(n uint64) { w.argument(0, n) }
func (w *valueWriter) array(n int)   { w.argument(4, uint64(n)) }
func (w *valueWriter) text(s string) {
	w.argument(3, uint64(len(s)))
	if w.data != nil {
		copy(w.data[w.n:], s)
	}
	w.n += len(s)
}
func (w *valueWriter) digest(d Digest) {
	if !d.Valid() {
		w.err = fail(CodeDescriptor, "invalid digest")
		return
	}
	w.argument(2, 32)
	for i := 0; i < 64; i += 2 {
		w.byte(hexNibble(d[i])<<4 | hexNibble(d[i+1]))
	}

}
func hexNibble(c byte) byte {
	if c <= '9' {
		return c - '0'
	}
	return c - 'a' + 10
}

// CBORSize measures the canonical schema encoding without allocating its bytes.
func CBORSize(value any) (int, error) {
	if value == nil {
		return 0, fail(CodeInvalid, "nil value")
	}
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer && v.IsNil() {
		return 0, fail(CodeInvalid, "nil value")
	}
	w := valueWriter{}
	writeValue(&w, value)
	if w.err != nil {
		return 0, w.err
	}
	if w.n > MaxDecodedSize {
		return 0, fail(CodeSize, "decoded value too large")
	}
	return w.n, nil
}

func writeValue(w *valueWriter, value any) {
	switch v := value.(type) {
	case binaryValue:
		v.appendCBOR(w)
	case uint8:
		w.uint(uint64(v))
	case uint16:
		w.uint(uint64(v))
	case uint32:
		w.uint(uint64(v))
	case uint64:
		w.uint(v)
	case Kind:
		w.uint(uint64(v))
	case Role:
		w.uint(uint64(v))
	case string:
		w.text(v)
	default:
		w.err = fail(CodeInvalid, "unsupported CBOR value")
	}
}

// MarshalValue encodes one fixed-schema record, row, key or unsigned scalar.
// It does not replace record/context validation. Nil slices encode as arrays.
func MarshalValue(value any) ([]byte, error) {
	if value == nil {
		return nil, fail(CodeInvalid, "nil value")
	}
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer && v.IsNil() {
		return nil, fail(CodeInvalid, "nil value")
	}
	w := valueWriter{}
	writeValue(&w, value)
	if w.err != nil {
		return nil, w.err
	}
	if w.n > MaxDecodedSize {
		return nil, fail(CodeSize, "decoded value too large")
	}
	data := make([]byte, w.n)
	w = valueWriter{data: data}
	writeValue(&w, value)
	if w.err != nil {
		return nil, w.err
	}
	return data, nil
}

// valueReader never borrows decoded strings or slices from its input. Wire
// validation precedes typed allocation. Non-shortest arguments are remembered
// until typing succeeds, preserving overflow/shape before canonicality errors.
type valueReader struct {
	data         []byte
	at           int
	err          error
	noncanonical bool
	preflight    bool
}

func (r *valueReader) argument(major byte) uint64 {
	if r.err != nil {
		return 0
	}
	if r.at >= len(r.data) {
		r.err = fail(CodeTruncated, "short CBOR")
		return 0
	}
	first := r.data[r.at]
	r.at++
	ai := first & 31
	if first>>5 != major || ai >= 28 {
		r.err = fail(CodeMalformed, "CBOR field type")
		return 0
	}
	if ai < 24 {
		return uint64(ai)
	}
	width := 1 << uint(ai-24)
	if width > len(r.data)-r.at {
		r.err = fail(CodeTruncated, "short CBOR argument")
		return 0
	}
	var n uint64
	for i := 0; i < width; i++ {
		n = n<<8 | uint64(r.data[r.at])
		r.at++
	}
	if n < 24 || width > 1 && n <= math.MaxUint8 || width > 2 && n <= math.MaxUint16 || width > 4 && n <= math.MaxUint32 {
		r.noncanonical = true
	}
	return n
}
func (r *valueReader) uint(bits int) uint64 {
	n := r.argument(0)
	if r.err == nil && bits < 64 && n>>uint(bits) != 0 {
		r.err = fail(CodeOverflow, "unsigned integer width")
	}
	return n
}
func (r *valueReader) array() int {
	n := r.argument(4)
	if r.err != nil {
		return 0
	}
	if n > 1<<20 {
		r.err = fail(CodeSize, "array limit")
		return 0
	}
	// Every child needs at least one byte, even before its type is known.
	if n > uint64(len(r.data)-r.at) {
		r.err = fail(CodeTruncated, "short CBOR array")
		return 0
	}
	return int(n)
}
func (r *valueReader) fixedArray(want int) {
	n := r.array()
	if r.err == nil && n != want {
		r.err = fail(CodeMalformed, "record array length")
	}
}
func (r *valueReader) bytes(major byte) []byte {
	n := r.argument(major)
	if r.err != nil {
		return nil
	}
	if n > uint64(len(r.data)-r.at) {
		r.err = fail(CodeTruncated, "short CBOR string")
		return nil
	}
	data := r.data[r.at : r.at+int(n)]
	r.at += int(n)
	if major == 3 && !utf8.Valid(data) {
		r.err = fail(CodeMalformed, "invalid UTF-8")
		return nil
	}
	return data
}
func (r *valueReader) text() string {
	bytes := r.bytes(3)
	if r.preflight {
		return ""
	}
	return string(bytes)
}
func (r *valueReader) done() error {
	if r.err != nil {
		return r.err
	}
	if r.at != len(r.data) {
		return fail(CodeMalformed, "data after CBOR")
	}
	return nil
}

// CheckCBOR checks the bounded wire subset without allocating a typed value.
func CheckCBOR(raw []byte) error { return wireItem(raw) }

// CheckRowCBOR retains the native Item codec's tighter array bound.
func CheckRowCBOR(raw []byte) error {
	at := 0
	if err := scanItem(raw, &at, 1, rowWireLimits); err != nil {
		return err
	}
	if at != len(raw) {
		return fail(CodeMalformed, "data after CBOR")
	}
	return nil
}

// UnmarshalValue decodes a fixed-schema row/key into a non-nil typed pointer.
// Values used by tree Items are already canonical; this helper still checks
// the complete wire item and allocation bounds before touching the destination.
func UnmarshalValue(raw []byte, value any) error {
	if err := CheckRowCBOR(raw); err != nil {
		return err
	}
	r := valueReader{data: raw, preflight: true}
	readValue(&r, value)
	if err := r.done(); err != nil {
		return err
	}
	r = valueReader{data: raw}
	readValue(&r, value)
	return r.done()
}
func validText(s string) bool              { return utf8.ValidString(s) }
func (d Digest) appendCBOR(w *valueWriter) { w.digest(d) }
func (d Digest) validStrings() bool        { return validText(string(d)) }
func (d *Digest) readCBOR(r *valueReader) {
	b := r.bytes(2)
	if r.err == nil && len(b) != 32 {
		r.err = fail(CodeMalformed, "digest must contain 32 bytes")
	}
	if r.err == nil && !r.preflight {
		*d = Digest(hex.EncodeToString(b))
	}
}
func (k Key) appendCBOR(w *valueWriter) {
	switch k.Type {
	case TextKeyType:
		w.text(k.Text)
	case IDKeyType:
		w.uint(uint64(k.ID))
	case DigestKeyType:
		w.digest(k.Digest)
	default:
		w.err = fail(CodeInvalid, "unknown key type")
	}
}
func (k Key) validStrings() bool { return validText(k.Text) && k.Digest.validStrings() }
func (k *Key) readCBOR(r *valueReader) {
	if r.err != nil {
		return
	}
	if r.at == len(r.data) {
		r.err = fail(CodeTruncated, "missing key")
		return
	}
	*k = Key{}
	switch r.data[r.at] >> 5 {
	case 0:
		k.Type = IDKeyType
		k.ID = uint32(r.uint(32))
	case 2:
		k.Type = DigestKeyType
		k.Digest.readCBOR(r)
	case 3:
		k.Type = TextKeyType
		k.Text = r.text()
	default:
		r.err = fail(CodeMalformed, "invalid key type")
	}
}
func appendU32Slice(w *valueWriter, s []uint32) {
	w.array(len(s))
	for _, v := range s {
		w.uint(uint64(v))
	}
}
func readU32Slice(r *valueReader) []uint32 {
	n := r.array()
	if r.err != nil {
		return nil
	}
	if r.preflight {
		for i := 0; i < n; i++ {
			_ = r.uint(32)
			if r.err != nil {
				return nil
			}
		}
		return nil
	}
	out := make([]uint32, n)
	for i := range out {
		out[i] = uint32(r.uint(32))
		if r.err != nil {
			return nil
		}
	}
	return out
}
func (b PostingBody) appendCBOR(w *valueWriter) {
	if b.Chunked {
		w.array(5)
		w.uint(1)
		b.Root.appendCBOR(w)
		appendU32Slice(w, b.SummaryDocs)
		appendU32Slice(w, b.SummaryPrimary)
		appendU32Slice(w, b.SummaryVariant)
		return
	}
	w.array(2)
	w.uint(0)
	w.array(len(b.Postings))
	for _, row := range b.Postings {
		row.appendCBOR(w)
	}
}
func (b PostingBody) validStrings() bool {
	if !b.Root.validStrings() {
		return false
	}
	for _, row := range b.Postings {
		if !row.validStrings() {
			return false
		}
	}
	return true
}
func (b *PostingBody) readCBOR(r *valueReader) {
	*b = PostingBody{}
	arity := r.array()
	if r.err != nil {
		return
	}
	tag := r.uint(8)
	if r.err != nil {
		return
	}
	switch {
	case tag == 0 && arity == 2:
		n := r.array()
		if r.err != nil {
			return
		}
		if r.preflight {
			for i := 0; i < n; i++ {
				var row Posting
				row.readCBOR(r)
				if r.err != nil {
					return
				}
			}
			return
		}
		b.Postings = make([]Posting, n)
		for i := range b.Postings {
			b.Postings[i].readCBOR(r)
			if r.err != nil {
				return
			}
		}
	case tag == 1 && arity == 5:
		b.Chunked = true
		b.Root.readCBOR(r)
		b.SummaryDocs = readU32Slice(r)
		b.SummaryPrimary = readU32Slice(r)
		b.SummaryVariant = readU32Slice(r)
	case tag > 1:
		r.err = fail(CodeInvalid, "unknown body tag")
	default:
		r.err = fail(CodeMalformed, "record array length")
	}
}
func (b MemberBody) appendCBOR(w *valueWriter) {
	w.array(2)
	if b.Chunked {
		w.uint(1)
		b.Root.appendCBOR(w)
		return
	}
	w.uint(0)
	w.array(len(b.Docs))
	for _, id := range b.Docs {
		w.uint(uint64(id))
	}
}
func (b MemberBody) validStrings() bool { return b.Root.validStrings() }
func (b *MemberBody) readCBOR(r *valueReader) {
	*b = MemberBody{}
	r.fixedArray(2)
	tag := r.uint(8)
	if r.err != nil {
		return
	}
	switch tag {
	case 0:
		n := r.array()
		if r.err != nil {
			return
		}
		if r.preflight {
			for i := 0; i < n; i++ {
				_ = r.uint(32)
				if r.err != nil {
					return
				}
			}
			return
		}
		b.Docs = make([]uint32, n)
		for i := range b.Docs {
			b.Docs[i] = uint32(r.uint(32))
			if r.err != nil {
				return
			}
		}
	case 1:
		b.Chunked = true
		b.Root.readCBOR(r)
	default:
		r.err = fail(CodeInvalid, "unknown body tag")
	}
}

// bodyParts is the borrowing parser used by the public custom-CBOR methods.
// Its generic payload may be a byte string; only typed record decoding restricts
// byte strings to 32-byte digests.
func bodyParts(raw []byte) (uint8, []byte, error) {
	r := valueReader{data: raw}
	r.fixedArray(2)
	tag := r.uint(8)
	if r.err != nil {
		return 0, nil, r.err
	}
	start := r.at
	if err := scanItem(raw, &r.at, 1, wireLimits{arrays: 1 << 20, depth: 10, maps: 16}); err != nil {
		return 0, nil, err
	}
	if err := r.done(); err != nil {
		return 0, nil, err
	}
	if tag > 1 {
		return 0, nil, fail(CodeInvalid, "unknown body tag")
	}
	return uint8(tag), raw[start:r.at], nil
}

func (s SpanList) appendCBOR(w *valueWriter) {
	w.array(2)
	w.array(len(s))
	var prevEnd uint32
	for i, sp := range s {
		if i > 0 && sp.Start < prevEnd {
			w.err = fail(CodeInvalidSpan, "overlapping span")
			return
		}
		w.uint(uint64(sp.Start - prevEnd))
		prevEnd = sp.End
	}
	w.array(len(s))
	for _, sp := range s {
		if sp.End <= sp.Start {
			w.err = fail(CodeInvalidSpan, "empty span")
			return
		}
		w.uint(uint64(sp.End - sp.Start))
	}
}

func (s SpanList) validStrings() bool { return true }

func (s *SpanList) readCBOR(r *valueReader) {
	*s = nil
	r.fixedArray(2)
	if r.err != nil {
		return
	}
	nGaps := r.array()
	if r.err != nil {
		return
	}
	if r.preflight {
		for range nGaps {
			_ = r.uint(32)
			if r.err != nil {
				return
			}
		}
		nLens := r.array()
		if r.err != nil {
			return
		}
		if nLens != nGaps {
			r.err = fail(CodeInvalidSpan, "span gap/length count mismatch")
			return
		}
		for range nLens {
			ln := r.uint(32)
			if r.err != nil {
				return
			}
			if ln == 0 {
				r.err = fail(CodeInvalidSpan, "zero-length span")
				return
			}
		}
		return
	}
	out := make([]Span, nGaps)
	for i := range out {
		out[i].Start = uint32(r.uint(32))
		if r.err != nil {
			return
		}
	}
	nLens := r.array()
	if r.err != nil {
		return
	}
	if nLens != nGaps {
		r.err = fail(CodeInvalidSpan, "span gap/length count mismatch")
		return
	}
	var prevEnd uint64
	for i := range out {
		gap := uint64(out[i].Start)
		ln := r.uint(32)
		if r.err != nil {
			return
		}
		if ln == 0 {
			r.err = fail(CodeInvalidSpan, "zero-length span")
			return
		}
		start := prevEnd + gap
		end := start + ln
		if end > math.MaxUint32 {
			r.err = fail(CodeInvalidSpan, "span offset overflow")
			return
		}
		out[i] = Span{Start: uint32(start), End: uint32(end)}
		prevEnd = end
	}
	*s = SpanList(out)
}

func (tl TermList) appendCBOR(w *valueWriter) {
	w.array(len(tl))
	prevKey := ""
	for _, t := range tl {
		shared := 0
		if len(prevKey) > 0 {
			lim := min(len(prevKey), min(len(t.Key), 255))
			for shared < lim && prevKey[shared] == t.Key[shared] {
				shared++
			}
			for shared > 0 && ((shared < len(t.Key) && (t.Key[shared]&0xc0) == 0x80) || (shared < len(prevKey) && (prevKey[shared]&0xc0) == 0x80)) {
				shared--
			}
		}
		w.array(6)
		w.uint(uint64(shared))
		w.text(t.Key[shared:])
		w.uint(uint64(t.Field))
		w.uint(uint64(t.DF))
		w.array(len(t.Surfaces))
		for _, surf := range t.Surfaces {
			w.text(surf)
		}
		t.Body.appendCBOR(w)
		prevKey = t.Key
	}
}

func (tl TermList) validStrings() bool {
	for _, t := range tl {
		if !t.validStrings() {
			return false
		}
	}
	return true
}

func (tl *TermList) readCBOR(r *valueReader) {
	*tl = nil
	n := r.array()
	if r.err != nil {
		return
	}
	if r.preflight {
		prevLen := 0
		for range n {
			r.fixedArray(6)
			if r.err != nil {
				return
			}
			shared := int(r.uint(8))
			sufBytes := r.bytes(3)
			if r.err != nil {
				return
			}
			if shared > prevLen {
				r.err = fail(CodeInvalid, "term prefix exceeds previous key")
				return
			}
			prevLen = shared + len(sufBytes)
			_ = r.uint(8)
			_ = r.uint(32)
			ns := r.array()
			if r.err != nil {
				return
			}
			for range ns {
				_ = r.text()
				if r.err != nil {
					return
				}
			}
			var body PostingBody
			body.readCBOR(r)
			if r.err != nil {
				return
			}
		}
		return
	}
	out := make([]Term, n)
	prevKey := ""
	for i := range out {
		r.fixedArray(6)
		if r.err != nil {
			return
		}
		shared := int(r.uint(8))
		suffix := r.text()
		if r.err != nil {
			return
		}
		if shared > len(prevKey) || (shared < len(prevKey) && (prevKey[shared]&0xc0) == 0x80) {
			r.err = fail(CodeInvalid, "term prefix exceeds previous key or splits UTF-8 rune")
			return
		}
		var key string
		if shared == 0 {
			key = suffix
		} else {
			key = prevKey[:shared] + suffix
		}
		prevKey = key
		field := uint8(r.uint(8))
		df := uint32(r.uint(32))
		ns := r.array()
		if r.err != nil {
			return
		}
		surfaces := make([]string, ns)
		for j := range surfaces {
			surfaces[j] = r.text()
			if r.err != nil {
				return
			}
		}
		var body PostingBody
		body.readCBOR(r)
		if r.err != nil {
			return
		}
		out[i] = Term{Key: key, Field: field, DF: df, Surfaces: surfaces, Body: body}
	}
	*tl = TermList(out)
}
