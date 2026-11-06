package format

import (
	"errors"
	"fmt"
	"io"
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
	var own *Error
	if errors.As(err, &own) {
		return own
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return fail(CodeTruncated, "%v", err)
	}
	return fail(CodeMalformed, "%v", err)
}

// Context contains only expectations available from the parent or reader.
// Tree range/count/aggregate checks are performed by package tree.
type Context struct {
	Private  bool
	Analyser string
	Profile  string
	Field    string
	Key      string
	Value    string
}
