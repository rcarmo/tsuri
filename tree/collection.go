package tree

import (
	"bytes"
	"math"

	"gitea.local/rcarmo/tsuri/format"
)

// Collection supplies only the context needed by its leaf kind. All tree
// shapes, cuts, routing and edit windows are shared across collection roles.
type Collection struct {
	Role       format.Role
	Context    format.Context
	FieldCount uint32 // statistics aggregate width; includes body and title
	SortType   uint8
}

// Item owns the canonical encoding of one absolute-ID row. Its fields cannot
// be changed independently, and accessors never lend its mutable buffers.
type Item struct {
	role      format.Role
	key       format.Key
	data      []byte
	size      uint32
	value     any
	aggregate []uint64
}

func (i Item) Key() format.Key { return i.key }
func (i Item) CBOR() []byte {
	if len(i.data) != 0 {
		return bytes.Clone(i.data)
	}
	if i.value != nil {
		raw, _ := canonical.Marshal(i.value)
		return raw
	}
	return nil
}
func (i Item) EncodedSize() uint32 {
	if i.size != 0 {
		return i.size
	}
	return uint32(len(i.data))
}
func (i Item) Aggregate() []uint64 { return append([]uint64(nil), i.aggregate...) }

// RawItem wraps pre-validated canonical row CBOR from the private stream cache.
func (c Collection) RawItem(key format.Key, raw []byte, aggregate []uint64) (Item, error) {
	if !keyValid(c.Role, key) || len(raw) == 0 || uint64(len(raw)) > uint64(^uint32(0)) {
		return Item{}, fail(format.CodeInvalid, "invalid raw item")
	}
	return Item{role: c.Role, key: key, data: raw, size: uint32(len(raw)), aggregate: aggregate}, nil
}

// TrustedItem builds an Item for an owned in-process value without marshalling row CBOR twice.
func (c Collection) TrustedItem(value any) (Item, error) {
	if e := c.validate(); e != nil {
		return Item{}, e
	}
	key, aggregate, e := c.keyAndAggregate(value)
	if e != nil {
		return Item{}, e
	}
	n, e := format.CBORSize(value)
	if e != nil || n <= 0 || uint64(n) > uint64(^uint32(0)) {
		return Item{}, fail(format.CodeMalformed, "row size: %v", e)
	}
	record, e := c.single(value)
	if e != nil {
		return Item{}, e
	}
	if e = record.Validate(); e != nil {
		return Item{}, e
	}
	item := Item{role: c.Role, key: key, size: uint32(n), value: value, aggregate: aggregate}
	if e = c.checkItem(item); e != nil {
		return Item{}, e
	}
	return item, nil
}
func (c Collection) validate() error {
	if c.Role.LeafKind() == 0 || c.Role >= 64 && !c.Context.Private {
		return fail(format.CodeInvalid, "collection role or visibility")
	}
	if c.Role == format.RoleTerms && c.Context.Field != "" {
		return fail(format.CodeInvalid, "terms collection spans every field")
	}
	if c.Role == format.RoleStats && (c.FieldCount < 2 || c.FieldCount > math.MaxUint16+1) {
		return fail(format.CodeInvalid, "statistics field count")
	}
	return nil
}
func (c Collection) context() format.Context {
	ctx := c.Context
	if ctx.Analyser == "" {
		ctx.Analyser = format.Analyser
	}
	return ctx
}
func (c Collection) Item(value any) (Item, error) {
	if e := c.validate(); e != nil {
		return Item{}, e
	}
	item, e := c.pack(value)
	if e != nil {
		return Item{}, e
	}
	if e = format.CheckRowCBOR(item.data); e != nil {
		return Item{}, fail(format.CodeMalformed, "row decoding: %v", e)
	}
	record, e := c.single(value)
	if e != nil {
		return Item{}, e
	}
	if e = record.Validate(); e != nil {
		return Item{}, e
	}
	if e = c.checkItem(item); e != nil {
		return Item{}, e
	}
	return item, nil
}

// single constructs the same one-row record as leaf without decoding the
// freshly packed item. Validation still runs on the complete record.
func (c Collection) single(value any) (format.Record, error) {
	ctx := c.context()
	switch c.Role {
	case format.RoleTerms:
		return format.TermLeaf{Analyser: ctx.Analyser, Profile: ctx.Profile, Terms: []format.Term{value.(format.Term)}}, nil
	case format.RolePostings:
		return format.PostingChunk{Analyser: ctx.Analyser, Profile: ctx.Profile, Field: ctx.Field, Key: ctx.Key, Postings: []format.Posting{value.(format.Posting)}}, nil
	case format.RoleFilters:
		return format.FilterLeaf{Profile: ctx.Profile, Memberships: []format.Membership{value.(format.Membership)}}, nil
	case format.RoleMembers:
		return format.MemberChunk{Profile: ctx.Profile, Field: ctx.Field, Value: ctx.Value, Docs: []uint32{value.(uint32)}}, nil
	case format.RoleStats:
		return format.StatsLeaf{Profile: ctx.Profile, Rows: []format.StatRow{value.(format.StatRow)}}, nil
	case format.RoleValues:
		return format.ValuesLeaf{Profile: ctx.Profile, Rows: []format.ValueRow{value.(format.ValueRow)}}, nil
	case format.RoleSorts:
		return format.SortLeaf{Profile: ctx.Profile, Field: ctx.Field, Type: c.SortType, Rows: []format.SortRow{value.(format.SortRow)}}, nil
	case format.RoleDocs:
		return format.DocLeaf{Docs: []format.DocRecord{value.(format.DocRecord)}}, nil
	case format.RoleKeys:
		return format.KeyLeaf{Rows: []format.KeyRow{value.(format.KeyRow)}}, nil
	case format.RoleIntervals:
		return format.IntervalLeaf{Rows: []format.IntervalRow{value.(format.IntervalRow)}}, nil
	default:
		return nil, fail(format.CodeInvalid, "collection role")
	}
}

func (c Collection) checkItem(item Item) error {
	if item.role != c.Role {
		return fail(format.CodeInvalid, "item role differs")
	}
	if c.Role == format.RoleStats && len(item.aggregate) != int(c.FieldCount)*2 {
		return fail(format.CodeInvalid, "item statistics width differs")
	}
	return nil
}
func (c Collection) keyAndAggregate(value any) (format.Key, []uint64, error) {
	var key format.Key
	var aggregate []uint64
	switch c.Role {
	case format.RoleTerms:
		v, ok := value.(format.Term)
		if !ok {
			return format.Key{}, nil, fail(format.CodeInvalid, "term row type")
		}
		key = v.TreeKey()
	case format.RolePostings:
		v, ok := value.(format.Posting)
		if !ok {
			return format.Key{}, nil, fail(format.CodeInvalid, "posting row type")
		}
		key = format.IDKey(v.DocDelta)
	case format.RoleFilters:
		v, ok := value.(format.Membership)
		if !ok {
			return format.Key{}, nil, fail(format.CodeInvalid, "membership row type")
		}
		key = format.TextKey(v.Field + "\x00" + v.Value)
	case format.RoleMembers:
		v, ok := value.(uint32)
		if !ok {
			return format.Key{}, nil, fail(format.CodeInvalid, "member row type")
		}
		key = format.IDKey(v)
	case format.RoleStats:
		v, ok := value.(format.StatRow)
		if !ok {
			return format.Key{}, nil, fail(format.CodeInvalid, "statistics row type")
		}
		key = format.IDKey(v.DocDelta)
		aggregate = make([]uint64, int(c.FieldCount)*2)
		for _, f := range v.Fields {
			if uint32(f.Field) >= c.FieldCount {
				return format.Key{}, nil, fail(format.CodeInvalid, "statistics field outside manifest")
			}
			aggregate[int(f.Field)*2] = 1
			aggregate[int(f.Field)*2+1] = uint64(f.Words)
		}
	case format.RoleValues:
		v, ok := value.(format.ValueRow)
		if !ok {
			return format.Key{}, nil, fail(format.CodeInvalid, "values row type")
		}
		key = format.IDKey(v.DocDelta)
	case format.RoleSorts:
		v, ok := value.(format.SortRow)
		if !ok {
			return format.Key{}, nil, fail(format.CodeInvalid, "sort row type")
		}
		key = format.IDKey(v.DocDelta)
	case format.RoleDocs:
		v, ok := value.(format.DocRecord)
		if !ok {
			return format.Key{}, nil, fail(format.CodeInvalid, "document row type")
		}
		key = format.IDKey(v.DocID)
	case format.RoleKeys:
		v, ok := value.(format.KeyRow)
		if !ok {
			return format.Key{}, nil, fail(format.CodeInvalid, "source-key row type")
		}
		key = format.TextKey(v.SourceKey)
	case format.RoleIntervals:
		v, ok := value.(format.IntervalRow)
		if !ok {
			return format.Key{}, nil, fail(format.CodeInvalid, "interval row type")
		}
		key = format.DigestKey(v.Digest)
	default:
		return format.Key{}, nil, fail(format.CodeInvalid, "collection role")
	}
	if !keyValid(c.Role, key) {
		return format.Key{}, nil, fail(format.CodeInvalid, "row key")
	}
	return key, aggregate, nil
}
func (c Collection) pack(value any) (Item, error) {
	key, aggregate, e := c.keyAndAggregate(value)
	if e != nil {
		return Item{}, e
	}
	data, e := canonical.Marshal(value)
	if e != nil {
		return Item{}, fail(format.CodeMalformed, "row encoding: %v", e)
	}
	return Item{role: c.Role, key: key, data: data, size: uint32(len(data)), aggregate: aggregate}, nil
}
func decodeRow[T any](data []byte) (any, error) {
	var row T
	if err := format.UnmarshalValue(data, &row); err != nil {
		return nil, fail(format.CodeMalformed, "row decoding: %v", err)
	}
	return row, nil
}
func (c Collection) Value(item Item) (any, error) {
	if item.role != c.Role {
		return nil, fail(format.CodeInvalid, "item role")
	}
	if item.value != nil {
		return item.value, nil
	}
	switch c.Role {
	case format.RoleTerms:
		return decodeRow[format.Term](item.data)
	case format.RolePostings:
		return decodeRow[format.Posting](item.data)
	case format.RoleFilters:
		return decodeRow[format.Membership](item.data)
	case format.RoleMembers:
		return decodeRow[uint32](item.data)
	case format.RoleStats:
		return decodeRow[format.StatRow](item.data)
	case format.RoleValues:
		return decodeRow[format.ValueRow](item.data)
	case format.RoleSorts:
		return decodeRow[format.SortRow](item.data)
	case format.RoleDocs:
		return decodeRow[format.DocRecord](item.data)
	case format.RoleKeys:
		return decodeRow[format.KeyRow](item.data)
	case format.RoleIntervals:
		return decodeRow[format.IntervalRow](item.data)
	}
	return nil, fail(format.CodeInvalid, "collection role")
}

func (c Collection) leaf(items []Item) (format.Record, error) {
	values := make([]any, len(items))
	for i, item := range items {
		v, e := c.Value(item)
		if e != nil {
			return nil, e
		}
		values[i] = v
	}
	ctx := c.context()
	// IDs in Items are absolute. Each emitted leaf starts a new delta sequence.
	var previous uint32
	delta := func(id uint32, i int) (uint32, error) {
		if i > 0 && id <= previous {
			return 0, fail(format.CodeOrder, "document IDs")
		}
		d := id
		if i > 0 {
			d = id - previous
		}
		previous = id
		return d, nil
	}
	switch c.Role {
	case format.RoleTerms:
		r := format.TermLeaf{Analyser: ctx.Analyser, Profile: ctx.Profile}
		for _, v := range values {
			r.Terms = append(r.Terms, v.(format.Term))
		}
		return r, nil
	case format.RolePostings:
		r := format.PostingChunk{Analyser: ctx.Analyser, Profile: ctx.Profile, Field: ctx.Field, Key: ctx.Key}
		for i, v := range values {
			row := v.(format.Posting)
			d, e := delta(row.DocDelta, i)
			if e != nil {
				return nil, e
			}
			row.DocDelta = d
			r.Postings = append(r.Postings, row)
		}
		return r, nil
	case format.RoleFilters:
		r := format.FilterLeaf{Profile: ctx.Profile}
		for _, v := range values {
			r.Memberships = append(r.Memberships, v.(format.Membership))
		}
		return r, nil
	case format.RoleMembers:
		r := format.MemberChunk{Profile: ctx.Profile, Field: ctx.Field, Value: ctx.Value}
		for i, v := range values {
			d, e := delta(v.(uint32), i)
			if e != nil {
				return nil, e
			}
			r.Docs = append(r.Docs, d)
		}
		return r, nil
	case format.RoleStats:
		r := format.StatsLeaf{Profile: ctx.Profile}
		for i, v := range values {
			row := v.(format.StatRow)
			d, e := delta(row.DocDelta, i)
			if e != nil {
				return nil, e
			}
			row.DocDelta = d
			r.Rows = append(r.Rows, row)
		}
		return r, nil
	case format.RoleValues:
		r := format.ValuesLeaf{Profile: ctx.Profile}
		for i, v := range values {
			row := v.(format.ValueRow)
			d, e := delta(row.DocDelta, i)
			if e != nil {
				return nil, e
			}
			row.DocDelta = d
			r.Rows = append(r.Rows, row)
		}
		return r, nil
	case format.RoleSorts:
		r := format.SortLeaf{Profile: ctx.Profile, Field: ctx.Field, Type: c.SortType}
		for i, v := range values {
			row := v.(format.SortRow)
			d, e := delta(row.DocDelta, i)
			if e != nil {
				return nil, e
			}
			row.DocDelta = d
			r.Rows = append(r.Rows, row)
		}
		return r, nil
	case format.RoleDocs:
		r := format.DocLeaf{}
		for _, v := range values {
			r.Docs = append(r.Docs, v.(format.DocRecord))
		}
		return r, nil
	case format.RoleKeys:
		r := format.KeyLeaf{}
		for _, v := range values {
			r.Rows = append(r.Rows, v.(format.KeyRow))
		}
		return r, nil
	case format.RoleIntervals:
		r := format.IntervalLeaf{}
		for _, v := range values {
			r.Rows = append(r.Rows, v.(format.IntervalRow))
		}
		return r, nil
	}
	return nil, fail(format.CodeInvalid, "collection role")
}
func (c Collection) split(record format.Record) ([]Item, error) {
	if record.Kind() != c.Role.LeafKind() {
		return nil, fail(format.CodeInvalid, "leaf role")
	}
	var values []any
	var absolute uint64
	add := func(d uint32) (uint32, error) {
		absolute += uint64(d)
		if absolute > math.MaxUint32 {
			return 0, fail(format.CodeOverflow, "absolute ID")
		}
		return uint32(absolute), nil
	}
	switch r := record.(type) {
	case *format.TermLeaf:
		for _, v := range r.Terms {
			values = append(values, v)
		}
	case *format.PostingChunk:
		for _, v := range r.Postings {
			id, e := add(v.DocDelta)
			if e != nil {
				return nil, e
			}
			v.DocDelta = id
			values = append(values, v)
		}
	case *format.FilterLeaf:
		for _, v := range r.Memberships {
			values = append(values, v)
		}
	case *format.MemberChunk:
		for _, d := range r.Docs {
			id, e := add(d)
			if e != nil {
				return nil, e
			}
			values = append(values, id)
		}
	case *format.StatsLeaf:
		for _, v := range r.Rows {
			id, e := add(v.DocDelta)
			if e != nil {
				return nil, e
			}
			v.DocDelta = id
			values = append(values, v)
		}
	case *format.ValuesLeaf:
		for _, v := range r.Rows {
			id, e := add(v.DocDelta)
			if e != nil {
				return nil, e
			}
			v.DocDelta = id
			values = append(values, v)
		}
	case *format.SortLeaf:
		if r.Type != c.SortType {
			return nil, fail(format.CodeInvalid, "sort type differs from context")
		}
		for _, v := range r.Rows {
			id, e := add(v.DocDelta)
			if e != nil {
				return nil, e
			}
			v.DocDelta = id
			values = append(values, v)
		}
	case *format.DocLeaf:
		for _, v := range r.Docs {
			values = append(values, v)
		}
	case *format.KeyLeaf:
		for _, v := range r.Rows {
			values = append(values, v)
		}
	case *format.IntervalLeaf:
		for _, v := range r.Rows {
			values = append(values, v)
		}
	default:
		return nil, fail(format.CodeInvalid, "leaf type")
	}
	rows := make([]Item, len(values))
	for i, v := range values {
		item, e := c.pack(v)
		if e != nil {
			return nil, e
		}
		rows[i] = item
	}
	return rows, nil
}
