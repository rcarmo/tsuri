package state

import (
	"bytes"
	"encoding/json"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

// Root is the compact, role-typed JSON representation of a format root.
type Root format.Root

func (r Root) Native() format.Root { return format.Root(r) }
func rootKey(k format.Key) any {
	switch k.Type {
	case format.IDKeyType:
		return k.ID
	case format.TextKeyType:
		return k.Text
	case format.DigestKeyType:
		return k.Digest
	}
	return nil
}
func (r Root) MarshalJSON() ([]byte, error) {
	entries := make([]any, 0, len(r.Entries))
	for _, e := range r.Entries {
		agg := e.Aggregate
		if agg == nil {
			agg = []uint64{}
		}
		entries = append(entries, [5]any{rootKey(e.Low), rootKey(e.High), e.Child, e.Count, agg})
	}
	return json.Marshal([3]any{r.Role, r.Level, entries})
}
func descriptor(data []byte) (format.Descriptor, error) {
	var d format.Descriptor
	if _, e := fields(data, "kind", "digest", "stored_size", "decoded_size"); e != nil {
		return d, e
	}
	e := decodeJSON(data, &d)
	return d, e
}
func (r *Root) UnmarshalJSON(data []byte) error {
	parts, e := tuple(data, 3)
	if e != nil {
		return e
	}
	var result Root
	if e = decodeJSON(parts[0], &result.Role); e != nil {
		return e
	}
	if e = decodeJSON(parts[1], &result.Level); e != nil {
		return e
	}
	var entries []json.RawMessage
	if e = decodeJSON(parts[2], &entries); e != nil {
		return e
	}
	key := func(raw []byte) (format.Key, error) {
		switch result.Role {
		case format.RoleDocs:
			var id uint32
			e := decodeJSON(raw, &id)
			return format.IDKey(id), e
		case format.RoleKeys:
			var s string
			e := decodeJSON(raw, &s)
			return format.TextKey(s), e
		case format.RoleIntervals:
			var d format.Digest
			e := decodeJSON(raw, &d)
			return format.DigestKey(d), e
		}
		return format.Key{}, fail(CodeCorruptState, "unknown private tree role")
	}
	result.Entries = make([]format.Entry, 0, len(entries))
	for _, raw := range entries {
		p, e := tuple(raw, 5)
		if e != nil {
			return e
		}
		var entry format.Entry
		if entry.Low, e = key(p[0]); e != nil {
			return e
		}
		if entry.High, e = key(p[1]); e != nil {
			return e
		}
		if entry.Child, e = descriptor(p[2]); e != nil {
			return e
		}
		if e = decodeJSON(p[3], &entry.Count); e != nil {
			return e
		}
		if e = decodeJSON(p[4], &entry.Aggregate); e != nil {
			return e
		}
		result.Entries = append(result.Entries, entry)
	}
	*r = result
	return nil
}
func (r Root) validate(role format.Role) error {
	if r.Role != role {
		return fail(CodeCorruptState, "private root role mismatch")
	}
	if e := r.Native().Validate(); e != nil {
		return corrupt(e)
	}
	for _, entry := range r.Entries {
		if role == format.RoleKeys && (!keyValid(entry.Low.Text) || !keyValid(entry.High.Text)) {
			return fail(CodeCorruptState, "invalid source-key range")
		}
	}
	if len(r.Entries) > 0 {
		b, e := format.PayloadCBOR(format.Node(r.Native()))
		if e != nil {
			return corrupt(e)
		}
		if len(b) > tree.RootLimit {
			return fail(CodeCorruptState, "embedded root size limit")
		}
	}
	return nil
}
func sameRoot(a, b Root) bool {
	x, e := a.MarshalJSON()
	if e != nil {
		return false
	}
	y, e := b.MarshalJSON()
	return e == nil && bytes.Equal(x, y)
}
