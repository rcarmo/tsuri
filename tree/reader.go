package tree

import (
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/format"
)

// CheckRoot validates embedded routing metadata without reading a child.
func CheckRoot(c Collection, root format.Root) error { return checkRoot(c, root) }

// CheckKey validates a route key in its collection's key domain.
func CheckKey(c Collection, key format.Key) error {
	if err := c.validate(); err != nil {
		return err
	}
	// A terms prefix route may stop before the key/field separator.
	prefix := c.Role == format.RoleTerms && key.Type == format.TextKeyType && key.Text != "" && utf8.ValidString(key.Text) && strings.Count(key.Text, "\x00") == 0
	if !prefix && !keyValid(c.Role, key) {
		return fail(format.CodeInvalid, "route key differs from collection")
	}
	return nil
}

// CheckChild checks a decoded child against its parent reference and level.
// The record must be an immutable result of DecodeRecord.
func CheckChild(c Collection, parent format.Entry, level uint8, record format.Record) error {
	if err := c.validate(); err != nil {
		return err
	}
	if err := parent.Child.Validate(c.Context.Private); err != nil {
		return err
	}
	if level >= format.MaxLevels {
		return fail(format.CodeInvalid, "child level exceeds limit")
	}
	if err := format.CheckContext(record, c.context()); err != nil {
		return err
	}
	if record.Kind() != parent.Child.Kind {
		return fail(format.CodeKind, "decoded child kind differs from descriptor")
	}
	if level == 0 {
		_, err := checkedRows(c, parent, record)
		return err
	}
	_, err := checkedEntries(c, parent, level, record)
	return err
}
