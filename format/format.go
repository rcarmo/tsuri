// Package format encodes and decodes tsuri-format-v1 public objects.
//
// A stored object is a gzip stream of one CBOR envelope
// [magic, major, minor, kind, payload]. Decoding verifies the descriptor's
// size and SHA-256, bounds decompression, checks the envelope before the
// payload, rejects non-canonical CBOR and validates the typed record.
package format

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/fxamacker/cbor/v2"
)

// Format identity.
const (
	Magic = "tsuri"
	Major = 1
	Minor = 0
)

// Limits applied to every object regardless of its descriptor.
const (
	MaxStoredSize   = 8 << 20
	MaxDecodedSize  = 16 << 20
	maxNesting      = 10
	maxArrayLength  = 1 << 20
	compressionMode = gzip.BestCompression
)

// Kind identifies an object's record type.
type Kind uint8

// Object kinds.
const (
	KindPostings     Kind = 1
	KindDirectory    Kind = 2
	KindDocValues    Kind = 3
	KindFragment     Kind = 4
	KindFilters      Kind = 5
	KindQueryValues  Kind = 6
	KindFragmentRefs Kind = 7
	KindSortValues   Kind = 8
	KindPostingsRoot Kind = 9
	KindQueryStats   Kind = 10
)

func (k Kind) valid() bool { return k >= KindPostings && k <= KindQueryStats }

// Descriptor names a stored object and the limits its reader enforces.
type Descriptor struct {
	Kind        Kind   `json:"kind"`
	Digest      string `json:"digest"`
	StoredSize  uint32 `json:"stored_size"`
	DecodedSize uint32 `json:"decoded_size"`
}

// Path returns the object's path relative to the index root.
func (d Descriptor) Path() string {
	dir := "objects"
	if d.Kind == KindFragment {
		dir = "fragments"
	}
	return dir + "/" + d.Digest + ".cbor.gz"
}

// Code classifies a decoding or validation failure.
type Code string

// Error codes.
const (
	CodeDescriptor        Code = "descriptor"
	CodeDigest            Code = "digest_mismatch"
	CodeSize              Code = "size_limit"
	CodeTruncated         Code = "truncated"
	CodeMalformed         Code = "malformed"
	CodeUnsupportedMajor  Code = "unsupported_major"
	CodeKind              Code = "kind_mismatch"
	CodeNonCanonical      Code = "non_canonical"
	CodeOverflow          Code = "overflow"
	CodeInvalidSpan       Code = "invalid_span"
	CodeDuplicate         Code = "duplicate"
	CodeOrder             Code = "order"
	CodeInvalid           Code = "invalid"
	CodeAnalyser          Code = "incompatible_analyser"
	CodeUnsupportedSchema Code = "unsupported_schema"
)

// Error is a typed format failure.
type Error struct {
	Code Code
	Msg  string
	Err  error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("tsuri format: %s: %s: %v", e.Code, e.Msg, e.Err)
	}
	return fmt.Sprintf("tsuri format: %s: %s", e.Code, e.Msg)
}

func (e *Error) Unwrap() error { return e.Err }

func fail(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// CodeOf returns the code of a format error, or "" for other errors.
func CodeOf(err error) Code {
	var fe *Error
	if errors.As(err, &fe) {
		return fe.Code
	}
	return ""
}

var (
	encMode cbor.EncMode
	decMode cbor.DecMode
)

func init() {
	var err error
	opts := cbor.CoreDetEncOptions()
	opts.NilContainers = cbor.NilContainerAsEmpty
	encMode, err = opts.EncMode()
	if err != nil {
		panic(err)
	}
	decMode, err = cbor.DecOptions{
		DupMapKey:        cbor.DupMapKeyEnforcedAPF,
		IndefLength:      cbor.IndefLengthForbidden,
		TagsMd:           cbor.TagsForbidden,
		MaxNestedLevels:  maxNesting,
		MaxArrayElements: maxArrayLength,
		MaxMapPairs:      16,
		UTF8:             cbor.UTF8RejectInvalid,
	}.DecMode()
	if err != nil {
		panic(err)
	}
}

type envelope struct {
	_       struct{} `cbor:",toarray"`
	Magic   string
	Major   uint32
	Minor   uint32
	Kind    Kind
	Payload cbor.RawMessage
}

// Record is a typed object payload.
type Record interface {
	Kind() Kind
	Validate() error
}

// One idle compressor avoids allocating work buffers for every object.
// Concurrent encoders own separate writers; only the idle cache is bounded.
type compressionDestination struct{ target io.Writer }

func (d *compressionDestination) Write(p []byte) (int, error) {
	if d.target == nil {
		return 0, io.ErrClosedPipe
	}
	return d.target.Write(p)
}

type reusableCompressor struct {
	writer      *gzip.Writer
	destination compressionDestination
}

var idleCompressor = make(chan *reusableCompressor, 1)

// Encode validates r and returns its stored bytes and descriptor.
func Encode(r Record) ([]byte, Descriptor, error) {
	if err := r.Validate(); err != nil {
		return nil, Descriptor{}, err
	}
	payload, err := encMode.Marshal(r)
	if err != nil {
		return nil, Descriptor{}, err
	}
	raw, err := encMode.Marshal(envelope{Magic: Magic, Major: Major, Minor: Minor, Kind: r.Kind(), Payload: payload})
	if err != nil {
		return nil, Descriptor{}, err
	}
	if len(raw) > MaxDecodedSize {
		return nil, Descriptor{}, fail(CodeSize, "decoded size %d exceeds %d", len(raw), MaxDecodedSize)
	}
	// Apply the reader's structural limits and UTF-8 rules to emitted bytes.
	if _, err := walkEncoding(raw, 0, 0, true); err != nil {
		return nil, Descriptor{}, err
	}
	var buf bytes.Buffer
	var compressor *reusableCompressor
	select {
	case compressor = <-idleCompressor:
		compressor.destination.target = &buf
		compressor.writer.Reset(&compressor.destination)
	default:
		compressor = &reusableCompressor{}
		compressor.destination.target = &buf
		compressor.writer, err = gzip.NewWriterLevel(&compressor.destination, compressionMode)
		if err != nil {
			return nil, Descriptor{}, err
		}
	}
	zw := compressor.writer
	closed := false
	defer func() {
		// Detach caller-owned output on error and panic as well, without a
		// second compressor reset. This is not secure erasure of work buffers.
		compressor.destination.target = nil
		if closed {
			select {
			case idleCompressor <- compressor:
			default:
			}
		}
	}()
	if _, err := zw.Write(raw); err != nil {
		return nil, Descriptor{}, err
	}
	if err := zw.Close(); err != nil {
		return nil, Descriptor{}, err
	}
	closed = true
	if buf.Len() > MaxStoredSize {
		return nil, Descriptor{}, fail(CodeSize, "stored size %d exceeds %d", buf.Len(), MaxStoredSize)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), Descriptor{Kind: r.Kind(), Digest: hex.EncodeToString(sum[:]), StoredSize: uint32(buf.Len()), DecodedSize: uint32(len(raw))}, nil
}

// Decode verifies stored against d and decodes it into r, whose Kind must
// equal d.Kind. On error r must be discarded.
func Decode(d Descriptor, stored []byte, r Record) error {
	if !d.Kind.valid() || d.Kind != r.Kind() || !isDigest(d.Digest) {
		return fail(CodeDescriptor, "invalid descriptor %+v for %T", d, r)
	}
	if d.StoredSize > MaxStoredSize || d.DecodedSize > MaxDecodedSize {
		return fail(CodeSize, "descriptor sizes %d/%d exceed limits", d.StoredSize, d.DecodedSize)
	}
	if uint64(len(stored)) != uint64(d.StoredSize) {
		return fail(CodeSize, "stored size %d, descriptor %d", len(stored), d.StoredSize)
	}
	sum := sha256.Sum256(stored)
	if hex.EncodeToString(sum[:]) != d.Digest {
		return fail(CodeDigest, "stored bytes do not match %s", d.Digest)
	}
	raw, err := gunzip(stored, d.DecodedSize)
	if err != nil {
		return err
	}
	if err := checkTypes(raw); err != nil {
		return err
	}
	if known, err := decodeTyped(raw, d, r); known {
		return err
	}
	var env envelope
	if err := decMode.Unmarshal(raw, &env); err != nil {
		return classify(err, "envelope")
	}
	if env.Magic != Magic {
		return fail(CodeMalformed, "magic %q", env.Magic)
	}
	if env.Major != Major {
		return fail(CodeUnsupportedMajor, "format major %d, supported %d", env.Major, Major)
	}
	if env.Kind != d.Kind {
		return fail(CodeKind, "object kind %d, descriptor %d", env.Kind, d.Kind)
	}
	if err := decMode.Unmarshal(env.Payload, r); err != nil {
		return classify(err, "payload")
	}
	if again, err := encMode.Marshal(env); err != nil || !bytes.Equal(again, raw) {
		return fail(CodeNonCanonical, "envelope is not in canonical encoding")
	}
	if again, err := encMode.Marshal(r); err != nil || !bytes.Equal(again, env.Payload) {
		return fail(CodeNonCanonical, "payload is not in canonical encoding")
	}
	return r.Validate()
}

// The wrapper owns the reader referenced by both gzip and flate. Resetting its
// input detaches caller storage without parsing a second gzip header.
type gzipDecoder struct {
	input  bytes.Reader
	reader gzip.Reader
}

var idleDecoder = make(chan *gzipDecoder, 1)

func gunzip(stored []byte, decodedSize uint32) ([]byte, error) {
	var decoder *gzipDecoder
	select {
	case decoder = <-idleDecoder:
	default:
		decoder = &gzipDecoder{}
	}
	success := false
	defer func() {
		decoder.input.Reset(nil)
		decoder.reader.Header = gzip.Header{}
		if success {
			select {
			case idleDecoder <- decoder:
			default:
			}
		}
	}()
	br, zr := &decoder.input, &decoder.reader
	br.Reset(stored)
	if err := zr.Reset(br); err != nil {
		return nil, &Error{Code: CodeTruncated, Msg: "gzip header", Err: err}
	}
	zr.Multistream(false)
	// Reserve the declared bound plus one probe byte, with no growth buffers.
	// Do not use ReadFull: reaching its bound can hide a simultaneous CRC error.
	raw := make([]byte, int(decodedSize)+1)
	used := 0
	for used < len(raw) {
		n, err := zr.Read(raw[used:])
		used += n
		if err != nil && err != io.EOF {
			return nil, &Error{Code: CodeTruncated, Msg: "gzip stream", Err: err}
		}
		if err == io.EOF {
			break
		}
		if n == 0 {
			return nil, &Error{Code: CodeTruncated, Msg: "gzip stream", Err: io.ErrNoProgress}
		}
	}
	if used > int(decodedSize) {
		return nil, fail(CodeSize, "decoded data exceeds declared %d bytes", decodedSize)
	}
	if used != int(decodedSize) {
		return nil, fail(CodeTruncated, "decoded %d bytes, declared %d", used, decodedSize)
	}
	raw = raw[:used:used]
	// Read to the end of the member so that its checksum is verified.
	if n, err := zr.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		return nil, &Error{Code: CodeTruncated, Msg: "gzip trailer", Err: err}
	}
	if br.Len() != 0 {
		return nil, fail(CodeMalformed, "%d bytes after gzip member", br.Len())
	}
	success = true
	return raw, nil
}

func classify(err error, where string) error {
	var te *cbor.UnmarshalTypeError
	switch {
	case errors.As(err, &te) && strings.Contains(te.Error(), "overflow"):
		return &Error{Code: CodeOverflow, Msg: where, Err: err}
	case errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF):
		return &Error{Code: CodeTruncated, Msg: where, Err: err}
	}
	return &Error{Code: CodeMalformed, Msg: where, Err: err}
}

func isDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// NewRecord returns an empty record of kind k, or nil for an unknown kind.
func NewRecord(k Kind) Record {
	switch k {
	case KindPostings:
		return &PostingsLeaf{}
	case KindDirectory:
		return &Directory{}
	case KindDocValues:
		return &DocValues{}
	case KindFilters:
		return &FilterLeaf{}
	case KindFragment:
		return &Fragment{}
	case KindQueryValues:
		return &QueryValues{}
	case KindFragmentRefs:
		return &FragmentRefs{}
	case KindSortValues:
		return &SortValues{}
	case KindPostingsRoot:
		return &PostingsRoot{}
	case KindQueryStats:
		return &QueryStats{}
	}
	return nil
}

// DecodeRecord decodes stored as the kind named by d. It returns a nil
// record with every error.
func DecodeRecord(d Descriptor, stored []byte) (Record, error) {
	r := NewRecord(d.Kind)
	if r == nil {
		return nil, fail(CodeDescriptor, "unknown kind %d", d.Kind)
	}
	if err := Decode(d, stored, r); err != nil {
		return nil, err
	}
	return r, nil
}

// checkTypes rejects any CBOR data item other than an unsigned integer, a
// text string or a definite-length array, including null and undefined,
// and data after the first item.
func checkTypes(raw []byte) error {
	end, err := walk(raw, 0, 0)
	if err != nil {
		return err
	}
	if end != len(raw) {
		return fail(CodeMalformed, "%d bytes after the CBOR item", len(raw)-end)
	}
	return nil
}

var simpleNames = map[byte]string{0xf4: "false", 0xf5: "true", 0xf6: "null", 0xf7: "undefined"}

func walk(raw []byte, at, depth int) (int, error) {
	return walkEncoding(raw, at, depth, false)
}

func walkEncoding(raw []byte, at, depth int, validateText bool) (int, error) {
	if depth > maxNesting {
		return 0, fail(CodeMalformed, "nesting deeper than %d", maxNesting)
	}
	if at >= len(raw) {
		return 0, fail(CodeTruncated, "CBOR ends at byte %d", at)
	}
	b := raw[at]
	major, info := b>>5, b&0x1f
	if major != 0 && major != 3 && major != 4 {
		name := simpleNames[b]
		if name == "" {
			name = fmt.Sprintf("major type %d", major)
		}
		return 0, fail(CodeMalformed, "CBOR %s at byte %d; only unsigned integers, text and arrays are allowed", name, at)
	}
	if info == 31 {
		return 0, fail(CodeMalformed, "indefinite length at byte %d", at)
	}
	if info > 27 {
		return 0, fail(CodeMalformed, "reserved additional information at byte %d", at)
	}
	var n uint64
	next := at + 1
	if info < 24 {
		n = uint64(info)
	} else {
		width := 1 << (info - 24)
		if next+width > len(raw) {
			return 0, fail(CodeTruncated, "CBOR head at byte %d", at)
		}
		for _, c := range raw[next : next+width] {
			n = n<<8 | uint64(c)
		}
		next += width
	}
	switch major {
	case 3:
		if n > uint64(len(raw)-next) {
			return 0, fail(CodeTruncated, "text at byte %d", at)
		}
		if validateText && !utf8.Valid(raw[next:next+int(n)]) {
			return 0, fail(CodeMalformed, "invalid UTF-8 text at byte %d", at)
		}
		return next + int(n), nil
	case 4:
		if n > maxArrayLength {
			return 0, fail(CodeSize, "array of %d elements at byte %d", n, at)
		}
		var err error
		for i := uint64(0); i < n; i++ {
			if next, err = walkEncoding(raw, next, depth+1, validateText); err != nil {
				return 0, err
			}
		}
	}
	return next, nil
}

// PayloadSize returns the encoded CBOR size of v, such as one postings term.
func PayloadSize(v any) (int, error) {
	b, err := encMode.Marshal(v)
	return len(b), err
}
