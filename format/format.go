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
	"errors"
	"fmt"
	"io"
	"strings"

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
	KindPostings  Kind = 1
	KindDirectory Kind = 2
	KindDocValues Kind = 3
	KindFragment  Kind = 4
)

func (k Kind) valid() bool { return k >= KindPostings && k <= KindFragment }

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
	CodeDescriptor       Code = "descriptor"
	CodeDigest           Code = "digest_mismatch"
	CodeSize             Code = "size_limit"
	CodeTruncated        Code = "truncated"
	CodeMalformed        Code = "malformed"
	CodeUnsupportedMajor Code = "unsupported_major"
	CodeKind             Code = "kind_mismatch"
	CodeNonCanonical     Code = "non_canonical"
	CodeOverflow         Code = "overflow"
	CodeInvalidSpan      Code = "invalid_span"
	CodeDuplicate        Code = "duplicate"
	CodeOrder            Code = "order"
	CodeInvalid          Code = "invalid"
	CodeAnalyser         Code = "incompatible_analyser"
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
	encMode, err = cbor.CoreDetEncOptions().EncMode()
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

// Encode validates r and returns its stored bytes and descriptor.
func Encode(r Record) ([]byte, Descriptor, error) {
	return nil, Descriptor{}, fail(CodeInvalid, "encoder not implemented")
}

// Decode verifies stored against d and decodes it into r, whose Kind must
// equal d.Kind. On error r must be discarded.
func Decode(d Descriptor, stored []byte, r Record) error {
	return fail(CodeInvalid, "decoder not implemented")
}

func gunzip(stored []byte, decodedSize uint32) ([]byte, error) {
	br := bytes.NewReader(stored)
	zr, err := gzip.NewReader(br)
	if err != nil {
		return nil, &Error{Code: CodeTruncated, Msg: "gzip header", Err: err}
	}
	zr.Multistream(false)
	raw, err := io.ReadAll(io.LimitReader(zr, int64(decodedSize)+1))
	if err != nil {
		return nil, &Error{Code: CodeTruncated, Msg: "gzip stream", Err: err}
	}
	if len(raw) > int(decodedSize) {
		return nil, fail(CodeSize, "decoded data exceeds declared %d bytes", decodedSize)
	}
	if len(raw) != int(decodedSize) {
		return nil, fail(CodeTruncated, "decoded %d bytes, declared %d", len(raw), decodedSize)
	}
	// Read to the end of the member so that its checksum is verified.
	if n, err := zr.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		return nil, &Error{Code: CodeTruncated, Msg: "gzip trailer", Err: err}
	}
	if br.Len() != 0 {
		return nil, fail(CodeMalformed, "%d bytes after gzip member", br.Len())
	}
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
	case KindFragment:
		return &Fragment{}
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
