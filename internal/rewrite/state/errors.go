// Package state implements Tsuri's private store and document-ID registry.
package state

import (
	"errors"
	"fmt"
)

type Code string

const (
	CodeCorruptState                 Code = "corrupt_state"
	CodeInvalidPlan                  Code = "invalid_plan"
	CodeInvalidReceipt               Code = "invalid_receipt"
	CodeBlocked                      Code = "blocked"
	CodeConflict                     Code = "conflict"
	CodeIDExhausted                  Code = "id_exhausted"
	CodeRevisionExhausted            Code = "revision_exhausted"
	CodeConfigChangeRequiresComplete Code = "config_change_requires_complete"
)

type Error struct {
	Code    Code
	Message string
	Cause   error
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }
func (e *Error) Unwrap() error { return e.Cause }
func CodeOf(e error) Code {
	var typed *Error
	if errors.As(e, &typed) {
		return typed.Code
	}
	return ""
}
func fail(code Code, message string, args ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(message, args...)}
}
