package format

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"reflect"
	"unicode/utf8"

	"github.com/fxamacker/cbor/v2"
)

// A capacity-one channel bounds idle codecs without sharing an active codec.
// Codecs are returned only after success; unwinding a panic cannot cache one.
type gzipSink struct{ output *bytes.Buffer }

func (s *gzipSink) Write(b []byte) (int, error) { return s.output.Write(b) }

type compressor struct {
	sink   gzipSink
	writer *gzip.Writer
}

var idleWriter = make(chan *compressor, 1)

type decompressor struct {
	input  bytes.Reader
	reader *gzip.Reader
}

var idleReader = make(chan *decompressor, 1)

func validUTF8(v reflect.Value) bool {
	if !v.IsValid() {
		return true
	}
	switch v.Kind() {
	case reflect.String:
		return utf8.ValidString(v.String())
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			return validUTF8(v.Elem())
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if !validUTF8(v.Field(i)) {
				return false
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			if !validUTF8(v.Index(i)) {
				return false
			}
		}
	}
	return true
}

// CheckRecord checks an in-memory typed record without encoding or retaining it.
func CheckRecord(r Record) error { return validate(r) }
func PayloadCBOR(r Record) ([]byte, error) {
	if e := CheckRecord(r); e != nil {
		return nil, e
	}
	b, e := encMode.Marshal(r)
	return b, typedError(e)
}
func CanonicalCBOR(r Record) ([]byte, error) {
	payload, e := PayloadCBOR(r)
	if e != nil {
		return nil, e
	}
	raw, e := encMode.Marshal([]any{Magic, uint64(Major), uint64(Minor), r.Kind(), cbor.RawMessage(payload)})
	if e != nil {
		return nil, typedError(e)
	}
	if len(raw) > MaxDecodedSize {
		return nil, fail(CodeSize, "decoded object too large")
	}
	if e = wireItem(raw); e != nil {
		return nil, e
	}
	return raw, nil
}
func Encode(r Record) ([]byte, Descriptor, error) {
	raw, e := CanonicalCBOR(r)
	if e != nil {
		return nil, Descriptor{}, e
	}
	var c *compressor
	select {
	case c = <-idleWriter:
	default:
		c = &compressor{}
		c.writer, e = gzip.NewWriterLevel(&c.sink, gzip.BestCompression)
		if e != nil {
			return nil, Descriptor{}, typedError(e)
		}
	}
	var out bytes.Buffer
	c.sink.output = &out
	c.writer.Reset(&c.sink)
	c.writer.Header = gzip.Header{OS: 255}
	if _, e = c.writer.Write(raw); e != nil {
		return nil, Descriptor{}, typedError(e)
	}
	if e = c.writer.Close(); e != nil {
		return nil, Descriptor{}, typedError(e)
	}
	buffer := out.Bytes()
	c.sink.output = nil
	if len(buffer) > MaxStoredSize {
		return nil, Descriptor{}, fail(CodeSize, "stored object too large")
	}
	// bytes.Buffer may retain substantially more capacity than the object.
	// Copy into an exact-length allocation before the caller retains it.
	stored := make([]byte, len(buffer))
	copy(stored, buffer)
	h := sha256.Sum256(stored)
	select {
	case idleWriter <- c:
	default:
	}
	return stored, Descriptor{Kind: r.Kind(), Digest: Digest(hex.EncodeToString(h[:])), StoredSize: uint32(len(stored)), DecodedSize: uint32(len(raw))}, nil
}
func gunzip(stored []byte, size uint32) ([]byte, *decompressor, error) {
	var c *decompressor
	select {
	case c = <-idleReader:
	default:
		c = &decompressor{}
	}
	c.input.Reset(stored)
	var e error
	if c.reader == nil {
		c.reader, e = gzip.NewReader(&c.input)
	} else {
		e = c.reader.Reset(&c.input)
	}
	if e != nil {
		return nil, nil, fail(CodeTruncated, "gzip header: %v", e)
	}
	c.reader.Multistream(false)
	// Avoid reserving the full declared size for a short or corrupt stream.
	// Small objects use one exact allocation; larger ones grow geometrically.
	capacity := min(int(size), 4096)
	raw := make([]byte, capacity)
	for used := 0; ; {
		n, err := io.ReadFull(c.reader, raw[used:])
		used += n
		if err != nil {
			return nil, nil, fail(CodeTruncated, "gzip: %v", err)
		}
		if used == int(size) {
			break
		}
		capacity = min(int(size), capacity*2)
		grown := make([]byte, capacity)
		copy(grown, raw)
		raw = grown
	}
	var extra [1]byte
	n, e := c.reader.Read(extra[:])
	if n != 0 {
		return nil, nil, fail(CodeSize, "decompression exceeds descriptor")
	}
	if e != io.EOF {
		return nil, nil, fail(CodeTruncated, "gzip: %v", e)
	}
	if c.input.Len() != 0 {
		return nil, nil, fail(CodeMalformed, "data after gzip member")
	}
	if e = c.reader.Close(); e != nil {
		return nil, nil, fail(CodeTruncated, "gzip close: %v", e)
	}
	return raw, c, nil
}
func DecodeRecord(stored []byte, d Descriptor, ctx Context) (Record, error) {
	if e := d.Validate(ctx.Private); e != nil {
		return nil, e
	}
	if len(stored) != int(d.StoredSize) {
		return nil, fail(CodeSize, "stored length differs")
	}
	h := sha256.Sum256(stored)
	if hex.EncodeToString(h[:]) != string(d.Digest) {
		return nil, fail(CodeDigest, "stored digest differs")
	}
	raw, reader, e := gunzip(stored, d.DecodedSize)
	if e != nil {
		return nil, e
	}
	// Read identity fields before any decoder traverses the payload. RawMessage
	// decoding itself checks nested limits and must not mask header failures.
	if e = envelopeIdentity(raw, d.Kind); e != nil {
		return nil, e
	}
	var envelope []cbor.RawMessage
	if e = decMode.Unmarshal(raw, &envelope); e != nil {
		return nil, typedError(e)
	}
	if len(envelope) != 5 {
		return nil, fail(CodeMalformed, "envelope must have five elements")
	}
	var magic string
	if e = decMode.Unmarshal(envelope[0], &magic); e != nil {
		return nil, typedError(e)
	}
	if magic != Magic {
		return nil, fail(CodeMalformed, "wrong magic")
	}
	var major uint64
	if e = decMode.Unmarshal(envelope[1], &major); e != nil {
		return nil, typedError(e)
	}
	if major != Major {
		return nil, fail(CodeUnsupportedMajor, "major %d", major)
	}
	var kind Kind
	if e = decMode.Unmarshal(envelope[3], &kind); e != nil {
		return nil, typedError(e)
	}
	if kind != d.Kind {
		return nil, fail(CodeKind, "envelope kind differs")
	}
	if e = wireItem(raw); e != nil {
		return nil, e
	}
	var minor uint64
	if e = decMode.Unmarshal(envelope[2], &minor); e != nil {
		return nil, typedError(e)
	}
	r := newRecord(kind)
	if r == nil {
		return nil, fail(CodeDescriptor, "unknown kind")
	}
	if e = decMode.Unmarshal(envelope[4], r); e != nil {
		return nil, typedError(e)
	}
	canonical, e := encMode.Marshal([]any{Magic, major, minor, kind, r})
	if e != nil {
		return nil, typedError(e)
	}
	if !bytes.Equal(canonical, raw) {
		return nil, fail(CodeNonCanonical, "non-deterministic CBOR")
	}
	if minor != Minor {
		return nil, fail(CodeInvalid, "unknown minor")
	}
	if e = r.Validate(); e != nil {
		return nil, e
	}
	if e = CheckContext(r, ctx); e != nil {
		return nil, e
	}
	reader.input.Reset(nil)
	reader.reader.Header = gzip.Header{}
	select {
	case idleReader <- reader:
	default:
	}
	return r, nil
}
func newRecord(k Kind) Record {
	switch k {
	case KindManifest:
		return &Manifest{}
	case KindNode:
		return &Node{}
	case KindTermLeaf:
		return &TermLeaf{}
	case KindPostingChunk:
		return &PostingChunk{}
	case KindFilterLeaf:
		return &FilterLeaf{}
	case KindMemberChunk:
		return &MemberChunk{}
	case KindStatsLeaf:
		return &StatsLeaf{}
	case KindValuesLeaf:
		return &ValuesLeaf{}
	case KindSortLeaf:
		return &SortLeaf{}
	case KindFragment:
		return &Fragment{}
	case KindDocLeaf:
		return &DocLeaf{}
	case KindKeyLeaf:
		return &KeyLeaf{}
	case KindIntervalLeaf:
		return &IntervalLeaf{}
	}
	return nil
}

// wireItem permits precisely the CBOR types admitted by TSURI-005. It runs
// after envelope identity checks, before typed payload decoding/canonicality.
func wireItem(raw []byte) error {
	offset := 0
	var visit func(int) error
	visit = func(depth int) error {
		if offset >= len(raw) {
			return fail(CodeTruncated, "short CBOR")
		}
		initial := raw[offset]
		offset++
		major, ai := initial>>5, initial&31
		if major != 0 && major != 2 && major != 3 && major != 4 || ai >= 28 {
			return fail(CodeMalformed, "forbidden CBOR type or length")
		}
		n := uint64(ai)
		if ai >= 24 {
			width := 1 << uint(ai-24)
			if len(raw)-offset < width {
				return fail(CodeTruncated, "short CBOR argument")
			}
			n = 0
			for i := 0; i < width; i++ {
				n = n<<8 | uint64(raw[offset])
				offset++
			}
		}
		switch major {
		case 2, 3:
			if n > uint64(len(raw)-offset) {
				return fail(CodeTruncated, "short string")
			}
			if major == 2 && n != 32 {
				return fail(CodeMalformed, "digest length")
			}
			if major == 3 && !utf8.Valid(raw[offset:offset+int(n)]) {
				return fail(CodeMalformed, "invalid UTF-8")
			}
			offset += int(n)
		case 4:
			if depth > 10 {
				return fail(CodeSize, "nesting limit")
			}
			if n > 1<<20 {
				return fail(CodeSize, "array limit")
			}
			for i := uint64(0); i < n; i++ {
				if e := visit(depth + 1); e != nil {
					return e
				}
			}
		}
		return nil
	}
	if e := visit(1); e != nil {
		return e
	}
	if offset != len(raw) {
		return fail(CodeMalformed, "trailing CBOR")
	}
	return nil
}
