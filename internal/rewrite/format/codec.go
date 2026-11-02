package format

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/fxamacker/cbor/v2"
)

type Code string

const (
	CodeDescriptor        Code = "descriptor"
	CodeSize              Code = "size_limit"
	CodeDigest            Code = "digest_mismatch"
	CodeTruncated         Code = "truncated"
	CodeMalformed         Code = "malformed"
	CodeUnsupportedSchema Code = "unsupported_schema"
	CodeUnsupportedMajor  Code = "unsupported_major"
	CodeKind              Code = "kind_mismatch"
	CodeNonCanonical      Code = "non_canonical"
	CodeOverflow          Code = "overflow"
	CodeInvalidSpan       Code = "invalid_span"
	CodeDuplicate         Code = "duplicate"
	CodeOrder             Code = "order"
	CodeInvalid           Code = "invalid"
	CodeAnalyser          Code = "incompatible_analyser"
)

type Error struct {
	Code    Code
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("tsuri format: %s: %s", e.Code, e.Message) }
func fail(code Code, message string, args ...any) *Error {
	return &Error{code, fmt.Sprintf(message, args...)}
}
func CodeOf(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}
func typedError(err error) error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	var nesting *cbor.MaxNestedLevelError
	var elements *cbor.MaxArrayElementsError
	if errors.As(err, &nesting) || errors.As(err, &elements) {
		return fail(CodeSize, "%v", err)
	}
	var typeErr *cbor.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.CBORType == "positive integer" && strings.HasPrefix(typeErr.GoType, "uint") {
		return fail(CodeOverflow, "%v", err)
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return fail(CodeTruncated, "%v", err)
	}
	return fail(CodeMalformed, "%v", err)
}

var encMode cbor.EncMode
var decMode cbor.DecMode

func init() {
	var err error
	options := cbor.CoreDetEncOptions()
	options.NilContainers = cbor.NilContainerAsEmpty
	encMode, err = options.EncMode()
	if err != nil {
		panic(err)
	}
	decMode, err = cbor.DecOptions{IndefLength: cbor.IndefLengthForbidden, TagsMd: cbor.TagsForbidden, MaxNestedLevels: 10, MaxArrayElements: 1 << 20, MaxMapPairs: 16, UTF8: cbor.UTF8RejectInvalid}.DecMode()
	if err != nil {
		panic(err)
	}
}

// Context contains only expectations available from the parent or reader.
// Tree range/count/aggregate checks are performed by package tree.
type Context struct {
	Private      bool
	Analyser     string
	Profile      string
	Field        string
	Key          string
	Value        string
	SurfaceCount *uint32
}

func nilRecord(r Record) bool {
	return r == nil || reflect.ValueOf(r).Kind() == reflect.Pointer && reflect.ValueOf(r).IsNil()
}
