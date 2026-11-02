package index

import (
	"context"
	"math"
	"slices"
	"sort"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

// FilterDocument is an assigned document's filter field/value sets.
type FilterDocument struct {
	ID      uint32
	Filters map[string][]string
}
type membershipKey struct{ field, value string }

// BuildFilters emits the complete filters/members closure without changing maps
// or slices supplied by the caller. Empty sets contribute no membership.
func BuildFilters(ctx context.Context, profile string, documents []FilterDocument) (tree.Result, error) {
	if err := ctx.Err(); err != nil {
		return tree.Result{}, err
	}
	if !validName(profile) {
		return tree.Result{}, invalid(format.CodeInvalid, "invalid filter profile")
	}
	if uint64(len(documents)) > math.MaxUint32 {
		return tree.Result{}, invalid(format.CodeOverflow, "too many documents")
	}
	ids := make(map[uint32]struct{}, len(documents))
	members := make(map[membershipKey]map[uint32]struct{})
	for _, doc := range documents {
		if err := ctx.Err(); err != nil {
			return tree.Result{}, err
		}
		if _, exists := ids[doc.ID]; exists {
			return tree.Result{}, invalid(format.CodeDuplicate, "duplicate document ID")
		}
		ids[doc.ID] = struct{}{}
		for field, values := range doc.Filters {
			if !validName(field) {
				return tree.Result{}, invalid(format.CodeInvalid, "invalid filter field")
			}
			for _, value := range values {
				if err := ctx.Err(); err != nil {
					return tree.Result{}, err
				}
				if !validName(value) {
					return tree.Result{}, invalid(format.CodeInvalid, "invalid filter value")
				}
				key := membershipKey{field, value}
				if members[key] == nil {
					members[key] = make(map[uint32]struct{})
				}
				members[key][doc.ID] = struct{}{}
			}
		}
	}
	keys := make([]membershipKey, 0, len(members))
	for key := range members {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		return a.field < b.field || a.field == b.field && a.value < b.value
	})
	collection := tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: profile}}
	items := make([]tree.Item, 0, len(keys))
	objects := make(map[format.Digest]tree.Object)
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return tree.Result{}, err
		}
		absolute := make([]uint32, 0, len(members[key]))
		for id := range members[key] {
			absolute = append(absolute, id)
		}
		slices.Sort(absolute)
		deltas := make([]uint32, len(absolute))
		var previous uint32
		for i, id := range absolute {
			deltas[i] = id - previous
			previous = id
		}
		row := format.Membership{Field: key.field, Value: key.value, Count: uint32(len(absolute)), Body: format.MemberBody{Docs: deltas}}
		raw, err := row.Body.MarshalCBOR()
		if err != nil {
			return tree.Result{}, err
		}
		if len(raw) > tree.InlineLimit {
			memberCollection := tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: profile, Field: key.field, Value: key.value}}
			memberItems := make([]tree.Item, 0, len(absolute))
			for _, id := range absolute {
				item, err := memberCollection.Item(id)
				if err != nil {
					return tree.Result{}, err
				}
				memberItems = append(memberItems, item)
			}
			result, err := tree.Build(ctx, memberCollection, memberItems)
			if err != nil {
				return tree.Result{}, err
			}
			row.Body = format.MemberBody{Chunked: true, Root: result.Root}
			for _, object := range result.Objects {
				objects[object.Descriptor.Digest] = object
			}
		}
		item, err := collection.Item(row)
		if err != nil {
			return tree.Result{}, err
		}
		items = append(items, item)
	}
	return finishCollection(ctx, collection, items, objects)
}
