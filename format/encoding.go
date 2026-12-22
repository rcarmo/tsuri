package format

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"math"
)

// A capacity-one channel bounds idle codecs without sharing an active codec.
// Codecs are returned only after success; unwinding a panic cannot cache one.
const maxCodecScratch = 256 << 10

type compressor struct {
	buffer bytes.Buffer
	writer *gzip.Writer
}

var idleWriter = make(chan *compressor, 4)

type decompressor struct {
	input   bytes.Reader
	reader  *gzip.Reader
	scratch []byte
}

var idleReader = make(chan *decompressor, 4)

// CheckRecord checks an in-memory typed record without encoding or retaining it.
func CheckRecord(r Record) error { return validate(r) }
func PayloadCBOR(r Record) ([]byte, error) {
	if e := CheckRecord(r); e != nil {
		return nil, e
	}
	return MarshalValue(r)
}
func CanonicalCBOR(r Record) ([]byte, error) {
	if err := CheckRecord(r); err != nil {
		return nil, err
	}
	w := valueWriter{}
	writeEnvelope(&w, r, Major, Minor)
	if w.err != nil {
		return nil, w.err
	}
	if w.n > MaxDecodedSize {
		return nil, fail(CodeSize, "decoded object too large")
	}
	raw := make([]byte, w.n)
	w = valueWriter{data: raw}
	writeEnvelope(&w, r, Major, Minor)
	if w.err != nil {
		return nil, w.err
	}
	if err := wireItem(raw); err != nil {
		return nil, err
	}
	return raw, nil
}
func writeEnvelope(w *valueWriter, r Record, major, minor uint64) {
	w.array(5)
	w.text(Magic)
	w.uint(major)
	w.uint(minor)
	w.uint(uint64(r.Kind()))
	writeValue(w, r)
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
		c.writer, e = gzip.NewWriterLevel(&c.buffer, gzip.BestCompression)
		if e != nil {
			return nil, Descriptor{}, typedError(e)
		}
	}
	c.buffer.Reset()
	c.writer.Reset(&c.buffer)
	c.writer.Header = gzip.Header{OS: 255}
	if _, e = c.writer.Write(raw); e != nil {
		return nil, Descriptor{}, typedError(e)
	}
	if e = c.writer.Close(); e != nil {
		return nil, Descriptor{}, typedError(e)
	}
	buffer := c.buffer.Bytes()
	if len(buffer) > MaxStoredSize {
		return nil, Descriptor{}, fail(CodeSize, "stored object too large")
	}
	// bytes.Buffer may retain substantially more capacity than the object.
	// Copy into an exact-length allocation before the caller retains it.
	stored := make([]byte, len(buffer))
	copy(stored, buffer)
	h := sha256.Sum256(stored)
	if c.buffer.Cap() > maxCodecScratch {
		c.buffer = bytes.Buffer{}
	} else {
		c.buffer.Reset()
	}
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
	capacity := min(int(size), max(4096, cap(c.scratch)))
	var raw []byte
	if cap(c.scratch) >= capacity {
		raw = c.scratch[:capacity]
	} else {
		raw = make([]byte, capacity)
	}
	c.scratch = nil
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
	if cap(raw) <= maxCodecScratch {
		c.scratch = raw[:0]
	}
	return raw[:len(raw):len(raw)], c, nil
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
	// Identity wins over malformed/deep payloads. Validate the entire bounded
	// wire item before any schema length becomes an allocation.
	if e = envelopeIdentity(raw, d.Kind); e != nil {
		return nil, e
	}
	if e = wireItem(raw); e != nil {
		return nil, e
	}
	cursor := valueReader{data: raw, preflight: true}
	cursor.fixedArray(5)
	_ = cursor.text()
	_ = cursor.uint(64)
	minor := cursor.uint(64)
	kind := Kind(cursor.uint(8))
	r := newRecord(kind)
	if r == nil {
		return nil, fail(CodeDescriptor, "unknown kind")
	}
	payloadAt := cursor.at
	readRecord(&cursor, r)
	if e = cursor.done(); e != nil {
		return nil, e
	}
	if cursor.noncanonical {
		return nil, fail(CodeNonCanonical, "non-deterministic CBOR")
	}
	if minor != Minor {
		return nil, fail(CodeInvalid, "unknown minor")
	}
	// The preflight above validates the complete typed shape with no slices or
	// strings allocated. Only a well-typed payload reaches materialisation.
	cursor = valueReader{data: raw, at: payloadAt}
	readRecord(&cursor, r)
	if e = cursor.done(); e != nil {
		return nil, e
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
	// Preserve structural failures before subset/type failures: a truncated
	// container is not made well-formed by an earlier forbidden child type.
	at := 0
	framing := recordWireLimits
	framing.framing = true
	if err := scanItem(raw, &at, 1, framing); err != nil {
		return err
	}
	if at != len(raw) {
		return fail(CodeMalformed, "trailing CBOR")
	}
	at = 0
	return scanItem(raw, &at, 1, recordWireLimits)
}

type wireLimits struct {
	arrays  uint64
	depth   int
	digests bool
	framing bool
	maps    uint64
}

var recordWireLimits = wireLimits{arrays: 1 << 20, depth: 10, digests: true, maps: 16}
var rowWireLimits = wireLimits{arrays: 131072, depth: 32, digests: true, maps: 131072}

func scanItem(raw []byte, offset *int, depth int, limits wireLimits) error {
	if *offset >= len(raw) {
		return fail(CodeTruncated, "short CBOR")
	}
	first := raw[*offset]
	*offset++
	major, ai := first>>5, first&31
	if ai >= 28 {
		return fail(CodeMalformed, "forbidden CBOR length")
	}
	if !limits.framing && major != 0 && major != 2 && major != 3 && major != 4 {
		return fail(CodeMalformed, "forbidden CBOR type")
	}
	n := uint64(ai)
	if ai >= 24 {
		width := 1 << uint(ai-24)
		if width > len(raw)-*offset {
			return fail(CodeTruncated, "short CBOR argument")
		}
		n = 0
		for i := 0; i < width; i++ {
			n = n<<8 | uint64(raw[*offset])
			*offset++
		}
	}
	switch major {
	case 2, 3:
		if n > uint64(math.MaxInt64) {
			return fail(CodeMalformed, "CBOR length overflows int")
		}
		if n > uint64(len(raw)-*offset) {
			return fail(CodeTruncated, "short string")
		}
		if !limits.framing {
			if major == 2 && limits.digests && n != 32 {
				return fail(CodeMalformed, "digest length")
			}
			if major == 3 && !validText(string(raw[*offset:*offset+int(n)])) {
				return fail(CodeMalformed, "invalid UTF-8")
			}
		}
		*offset += int(n)
	case 4, 5:
		if depth > limits.depth {
			return fail(CodeSize, "nesting limit")
		}
		if n > uint64(math.MaxInt64) {
			return fail(CodeMalformed, "CBOR length overflows int")
		}
		children := n
		if major == 4 {
			if n > limits.arrays {
				return fail(CodeSize, "array limit")
			}
		} else {
			if n > limits.maps {
				return fail(CodeMalformed, "map pair limit")
			}
			children *= 2
		}
		for i := uint64(0); i < children; i++ {
			if err := scanItem(raw, offset, depth+1, limits); err != nil {
				return err
			}
		}
	case 6:
		return fail(CodeMalformed, "forbidden CBOR tag")
	case 7:
		if ai == 24 && n < 32 {
			return fail(CodeMalformed, "invalid simple value")
		}
	}
	return nil
}
