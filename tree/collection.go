package tree

import (
	"bytes"
	"math"
	"strconv"

	"gitea.local/rcarmo/tsuri/format"
)

type Collection struct {
	Role     format.Role
	Context  format.Context
	SortType uint8
}

type Item struct {
	role  format.Role
	key   format.Key
	data  []byte
	size  uint32
	value any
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

func (c Collection) validate() error {
	if c.Role.LeafKind() == 0 {
		return fail(format.CodeInvalid, "collection role")
	}
	if c.Role == format.RoleTerms && c.Context.Field != "" {
		return fail(format.CodeInvalid, "terms collection spans every field")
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

func (c Collection) RawItem(key format.Key, raw []byte) (Item, error) {
	if !keyValid(c.Role, key) || len(raw) == 0 || uint64(len(raw)) > uint64(^uint32(0)) {
		return Item{}, fail(format.CodeInvalid, "invalid raw item")
	}
	return Item{role: c.Role, key: key, data: raw, size: uint32(len(raw))}, nil
}

func (c Collection) TrustedItem(value any) (Item, error) {
	if e := c.validate(); e != nil {
		return Item{}, e
	}
	key, e := c.keyOf(value)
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
	return Item{role: c.Role, key: key, size: uint32(n), value: value}, nil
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
	return item, nil
}

func parseContextField(field string) uint8 {
	v, err := strconv.ParseUint(field, 10, 8)
	if err != nil {
		return 0
	}
	return uint8(v)
}

func (c Collection) single(value any) (format.Record, error) {
	ctx := c.context()
	switch c.Role {
	case format.RoleTerms:
		return format.TermLeaf{Analyser: ctx.Analyser, Profile: ctx.Profile, Terms: format.TermList{value.(format.Term)}}, nil
	case format.RolePostings:
		dp, ok := value.(format.DocPosting)
		if !ok {
			return nil, fail(format.CodeInvalid, "posting row type")
		}
		surfs, posts, err := format.PackPostings(ctx.Key, []format.DocPosting{dp}, true)
		if err != nil {
			return nil, err
		}
		return format.PostingChunk{Analyser: ctx.Analyser, Profile: ctx.Profile, Field: parseContextField(ctx.Field), Key: ctx.Key, Surfaces: surfs, Postings: posts}, nil
	case format.RoleFilters:
		return format.FilterLeaf{Profile: ctx.Profile, Memberships: []format.Membership{value.(format.Membership)}}, nil
	case format.RoleMembers:
		return format.MemberChunk{Profile: ctx.Profile, Field: ctx.Field, Value: ctx.Value, Docs: []uint32{value.(uint32)}}, nil
	case format.RoleSorts:
		return format.SortLeaf{Profile: ctx.Profile, Field: ctx.Field, Type: c.SortType, Rows: []format.SortRow{value.(format.SortRow)}}, nil
	case format.RolePages:
		return format.PageLeaf{Profile: ctx.Profile, Pages: []format.PageRow{value.(format.PageRow)}}, nil
	default:
		return nil, fail(format.CodeInvalid, "collection role")
	}
}

func (c Collection) checkItem(item Item) error {
	if item.role != c.Role {
		return fail(format.CodeInvalid, "item role differs")
	}
	return nil
}

func (c Collection) keyOf(value any) (format.Key, error) {
	var key format.Key
	switch c.Role {
	case format.RoleTerms:
		v, ok := value.(format.Term)
		if !ok {
			return format.Key{}, fail(format.CodeInvalid, "term row type")
		}
		key = v.TreeKey()
	case format.RolePostings:
		v, ok := value.(format.DocPosting)
		if !ok {
			return format.Key{}, fail(format.CodeInvalid, "posting row type")
		}
		key = format.IDKey(v.DocID)
	case format.RoleFilters:
		v, ok := value.(format.Membership)
		if !ok {
			return format.Key{}, fail(format.CodeInvalid, "membership row type")
		}
		key = format.TextKey(v.Field + "\x00" + v.Value)
	case format.RoleMembers:
		v, ok := value.(uint32)
		if !ok {
			return format.Key{}, fail(format.CodeInvalid, "member row type")
		}
		key = format.IDKey(v)
	case format.RoleSorts:
		v, ok := value.(format.SortRow)
		if !ok {
			return format.Key{}, fail(format.CodeInvalid, "sort row type")
		}
		key = format.IDKey(v.DocDelta)
	case format.RolePages:
		v, ok := value.(format.PageRow)
		if !ok {
			return format.Key{}, fail(format.CodeInvalid, "page row type")
		}
		key = format.IDKey(v.DocDelta)
	default:
		return format.Key{}, fail(format.CodeInvalid, "collection role")
	}
	if !keyValid(c.Role, key) {
		return format.Key{}, fail(format.CodeInvalid, "row key")
	}
	return key, nil
}

func (c Collection) pack(value any) (Item, error) {
	key, e := c.keyOf(value)
	if e != nil {
		return Item{}, e
	}
	data, e := canonical.Marshal(value)
	if e != nil {
		return Item{}, fail(format.CodeMalformed, "row encoding: %v", e)
	}
	return Item{role: c.Role, key: key, data: data, size: uint32(len(data))}, nil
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
		return decodeRow[format.DocPosting](item.data)
	case format.RoleFilters:
		return decodeRow[format.Membership](item.data)
	case format.RoleMembers:
		return decodeRow[uint32](item.data)
	case format.RoleSorts:
		return decodeRow[format.SortRow](item.data)
	case format.RolePages:
		return decodeRow[format.PageRow](item.data)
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
		r := format.TermLeaf{Analyser: ctx.Analyser, Profile: ctx.Profile, Terms: make(format.TermList, 0, len(values))}
		for _, v := range values {
			r.Terms = append(r.Terms, v.(format.Term))
		}
		return r, nil
	case format.RolePostings:
		docs := make([]format.DocPosting, len(values))
		for i, v := range values {
			docs[i] = v.(format.DocPosting)
		}
		surfs, posts, e := format.PackPostings(ctx.Key, docs, true)
		if e != nil {
			return nil, e
		}
		return format.PostingChunk{
			Analyser: ctx.Analyser,
			Profile:  ctx.Profile,
			Field:    parseContextField(ctx.Field),
			Key:      ctx.Key,
			Surfaces: surfs,
			Postings: posts,
		}, nil
	case format.RoleFilters:
		r := format.FilterLeaf{Profile: ctx.Profile, Memberships: make([]format.Membership, 0, len(values))}
		for _, v := range values {
			r.Memberships = append(r.Memberships, v.(format.Membership))
		}
		return r, nil
	case format.RoleMembers:
		r := format.MemberChunk{Profile: ctx.Profile, Field: ctx.Field, Value: ctx.Value, Docs: make([]uint32, 0, len(values))}
		for i, v := range values {
			d, e := delta(v.(uint32), i)
			if e != nil {
				return nil, e
			}
			r.Docs = append(r.Docs, d)
		}
		return r, nil
	case format.RoleSorts:
		r := format.SortLeaf{Profile: ctx.Profile, Field: ctx.Field, Type: c.SortType, Rows: make([]format.SortRow, 0, len(values))}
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
	case format.RolePages:
		r := format.PageLeaf{Profile: ctx.Profile, Pages: make([]format.PageRow, 0, len(values))}
		for i, v := range values {
			row := v.(format.PageRow)
			d, e := delta(row.DocDelta, i)
			if e != nil {
				return nil, e
			}
			row.DocDelta = d
			r.Pages = append(r.Pages, row)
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
		docs, e := format.UnpackPostings(r.Key, r.Surfaces, r.Postings)
		if e != nil {
			return nil, e
		}
		for _, v := range docs {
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
	case *format.PageLeaf:
		for _, v := range r.Pages {
			id, e := add(v.DocDelta)
			if e != nil {
				return nil, e
			}
			v.DocDelta = id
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
