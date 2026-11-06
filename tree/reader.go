package tree

import (
	"math"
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
		summary, err := leafSummary(c, parent.Child, record)
		if err != nil {
			return err
		}
		if !sameEntry(summary, parent) {
			return fail(format.CodeInvalid, "leaf range/count/aggregate differs from parent")
		}
		return nil
	}
	_, err := checkedEntries(c, parent, level, record)
	return err
}

// leafSummary checks routing metadata directly on an already validated record.
// Unlike checkedRows it allocates neither Items nor per-row CBOR buffers.
func leafSummary(c Collection, child format.Descriptor, record format.Record) (format.Entry, error) {
	if record.Kind() != c.Role.LeafKind() {
		return format.Entry{}, fail(format.CodeInvalid, "leaf role differs")
	}
	summary := format.Entry{Child: child}
	var count int
	var absolute uint64
	addID := func(delta uint32) error {
		absolute += uint64(delta)
		if absolute > math.MaxUint32 {
			return fail(format.CodeOverflow, "absolute ID")
		}
		key := format.IDKey(uint32(absolute))
		if count == 0 {
			summary.Low = key
		}
		summary.High = key
		count++
		return nil
	}
	addKey := func(key format.Key) error {
		if !keyValid(c.Role, key) {
			return fail(format.CodeInvalid, "row key")
		}
		if count == 0 {
			summary.Low = key
		}
		summary.High = key
		count++
		return nil
	}
	switch r := record.(type) {
	case *format.TermLeaf:
		count = len(r.Terms)
		if count > 0 {
			summary.Low = r.Terms[0].TreeKey()
			summary.High = r.Terms[count-1].TreeKey()
		}
	case *format.FilterLeaf:
		count = len(r.Memberships)
		if count > 0 {
			a, b := r.Memberships[0], r.Memberships[count-1]
			summary.Low = format.TextKey(a.Field + "\x00" + a.Value)
			summary.High = format.TextKey(b.Field + "\x00" + b.Value)
		}
	case *format.PostingChunk:
		for _, row := range r.Postings {
			if err := addID(row.DocDelta); err != nil {
				return format.Entry{}, err
			}
		}
	case *format.MemberChunk:
		for _, delta := range r.Docs {
			if err := addID(delta); err != nil {
				return format.Entry{}, err
			}
		}
	case *format.ValuesLeaf:
		for _, row := range r.Rows {
			if err := addID(row.DocDelta); err != nil {
				return format.Entry{}, err
			}
		}
	case *format.SortLeaf:
		if r.Type != c.SortType {
			return format.Entry{}, fail(format.CodeInvalid, "sort type differs from context")
		}
		for _, row := range r.Rows {
			if err := addID(row.DocDelta); err != nil {
				return format.Entry{}, err
			}
		}
	case *format.StatsLeaf:
		summary.Aggregate = make([]uint64, int(c.FieldCount)*2)
		for _, row := range r.Rows {
			if err := addID(row.DocDelta); err != nil {
				return format.Entry{}, err
			}
			for _, field := range row.Fields {
				if uint32(field.Field) >= c.FieldCount {
					return format.Entry{}, fail(format.CodeInvalid, "statistics field outside manifest")
				}
				i := int(field.Field) * 2
				if summary.Aggregate[i] == math.MaxUint64 || uint64(field.Words) > math.MaxUint64-summary.Aggregate[i+1] {
					return format.Entry{}, fail(format.CodeOverflow, "aggregate sum")
				}
				summary.Aggregate[i]++
				summary.Aggregate[i+1] += uint64(field.Words)
			}
		}
	case *format.DocLeaf:
		for _, row := range r.Docs {
			if err := addKey(format.IDKey(row.DocID)); err != nil {
				return format.Entry{}, err
			}
		}
	case *format.KeyLeaf:
		for _, row := range r.Rows {
			if err := addKey(format.TextKey(row.SourceKey)); err != nil {
				return format.Entry{}, err
			}
		}
	case *format.IntervalLeaf:
		for _, row := range r.Rows {
			if err := addKey(format.DigestKey(row.Digest)); err != nil {
				return format.Entry{}, err
			}
		}
	default:
		return format.Entry{}, fail(format.CodeInvalid, "leaf type")
	}
	if count == 0 {
		return format.Entry{}, fail(format.CodeInvalid, "empty leaf")
	}
	if uint64(count) > math.MaxUint32 {
		return format.Entry{}, fail(format.CodeOverflow, "leaf count")
	}
	if !keyValid(c.Role, summary.Low) || !keyValid(c.Role, summary.High) {
		return format.Entry{}, fail(format.CodeInvalid, "row key")
	}
	summary.Count = uint32(count)
	return summary, nil
}
