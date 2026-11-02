package index

import (
	"context"
	"math"
	"slices"
	"sort"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

// FilterChange replaces one assigned document's filter contribution.
// Nil and empty sets both represent an absent contribution.
type FilterChange struct {
	ID            uint32
	Before, After map[string][]string
}

type membershipChange struct{ before, after map[uint32]struct{} }

func filterChanges(ctx context.Context, changes []FilterChange) (map[membershipKey]*membershipChange, error) {
	before, after := make([]FilterDocument, 0, len(changes)), make([]FilterDocument, 0, len(changes))
	for _, change := range changes {
		before = append(before, FilterDocument{ID: change.ID, Filters: change.Before})
		after = append(after, FilterDocument{ID: change.ID, Filters: change.After})
	}
	oldSets, err := collectFilters(ctx, before)
	if err != nil {
		return nil, err
	}
	newSets, err := collectFilters(ctx, after)
	if err != nil {
		return nil, err
	}
	byKey := make(map[membershipKey]*membershipChange, len(oldSets)+len(newSets))
	for key, ids := range oldSets {
		byKey[key] = &membershipChange{before: ids}
	}
	for key, ids := range newSets {
		if byKey[key] == nil {
			byKey[key] = &membershipChange{}
		}
		byKey[key].after = ids
	}
	return byKey, nil
}

// EditFilters returns the filters/member delta, not a complete closure.
func EditFilters(ctx context.Context, fetch tree.Fetch, profile string, root format.Root, changes []FilterChange) (tree.Result, error) {
	if err := ctx.Err(); err != nil {
		return tree.Result{}, err
	}
	if !validName(profile) {
		return tree.Result{}, invalid(format.CodeInvalid, "invalid filter profile")
	}
	byKey, err := filterChanges(ctx, changes)
	if err != nil {
		return tree.Result{}, err
	}
	collection := tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: profile}}
	mutations := make([]tree.Mutation, 0, len(byKey))
	objects := make(map[format.Digest]tree.Object)
	replaced := make(map[format.Digest]format.Descriptor)
	for _, key := range sortedMemberships(byKey) {
		lookupKey := format.TextKey(key.field + "\x00" + key.value)
		item, exists, err := tree.Lookup(ctx, fetch, collection, root, lookupKey)
		if err != nil {
			return tree.Result{}, err
		}
		old := format.Membership{Field: key.field, Value: key.value}
		if exists {
			value, err := collection.Value(item)
			if err != nil {
				return tree.Result{}, err
			}
			old = value.(format.Membership)
		}
		next, added, removed, err := editMembership(ctx, fetch, profile, old, byKey[key])
		if err != nil {
			return tree.Result{}, err
		}
		mutation := tree.Mutation{Key: lookupKey}
		if next != nil {
			value, err := collection.Item(*next)
			if err != nil {
				return tree.Result{}, err
			}
			mutation.Item = &value
		}
		mutations = append(mutations, mutation)
		for _, object := range added {
			objects[object.Descriptor.Digest] = object
		}
		for _, descriptor := range removed {
			replaced[descriptor.Digest] = descriptor
		}
	}
	result, err := tree.Edit(ctx, fetch, collection, root, mutations)
	if err != nil {
		return tree.Result{}, err
	}
	for _, object := range result.Objects {
		objects[object.Descriptor.Digest] = object
	}
	for _, descriptor := range result.Replaced {
		replaced[descriptor.Digest] = descriptor
	}
	result.Objects = objectList(objects)
	result.Replaced = make([]format.Descriptor, 0, len(replaced))
	for _, descriptor := range replaced {
		result.Replaced = append(result.Replaced, descriptor)
	}
	sort.Slice(result.Replaced, func(i, j int) bool { return result.Replaced[i].Digest < result.Replaced[j].Digest })
	return result, nil
}

func editedMemberIDs(change *membershipChange) []uint32 {
	ids := make([]uint32, 0, len(change.before)+len(change.after))
	for id := range change.before {
		ids = append(ids, id)
	}
	for id := range change.after {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func editMembership(ctx context.Context, fetch tree.Fetch, profile string, old format.Membership, change *membershipChange) (*format.Membership, []tree.Object, []format.Descriptor, error) {
	count := int64(old.Count) - int64(len(change.before)) + int64(len(change.after))
	if count < 0 {
		return nil, nil, nil, invalid(format.CodeInvalid, "previous memberships exceed count")
	}
	if count > math.MaxUint32 {
		return nil, nil, nil, invalid(format.CodeOverflow, "member count overflow")
	}
	key := membershipKey{old.Field, old.Value}
	if !old.Body.Chunked {
		rows := make(map[uint32]struct{}, len(old.Body.Docs))
		var id uint32
		for _, delta := range old.Body.Docs {
			id += delta
			rows[id] = struct{}{}
		}
		for _, id := range editedMemberIDs(change) {
			_, present := rows[id]
			_, expected := change.before[id]
			if present != expected {
				return nil, nil, nil, invalid(format.CodeInvalid, "previous membership differs")
			}
			if _, keep := change.after[id]; keep {
				rows[id] = struct{}{}
			} else {
				delete(rows, id)
			}
		}
		if int64(len(rows)) != count {
			return nil, nil, nil, invalid(format.CodeInvalid, "edited inline member count differs")
		}
		if count == 0 {
			return nil, nil, nil, nil
		}
		absolute := make([]uint32, 0, len(rows))
		for id := range rows {
			absolute = append(absolute, id)
		}
		slices.Sort(absolute)
		next, objects, err := membershipFromIDs(ctx, profile, key, absolute)
		return &next, objects, nil, err
	}
	collection := tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: profile, Field: old.Field, Value: old.Value}}
	mutations := make([]tree.Mutation, 0, len(change.before)+len(change.after))
	for _, id := range editedMemberIDs(change) {
		_, present, err := tree.Lookup(ctx, fetch, collection, old.Body.Root, format.IDKey(id))
		if err != nil {
			return nil, nil, nil, err
		}
		_, expected := change.before[id]
		if present != expected {
			return nil, nil, nil, invalid(format.CodeInvalid, "previous membership differs")
		}
		mutation := tree.Mutation{Key: format.IDKey(id)}
		if _, keep := change.after[id]; keep {
			item, err := collection.Item(id)
			if err != nil {
				return nil, nil, nil, err
			}
			mutation.Item = &item
		}
		mutations = append(mutations, mutation)
	}
	if count == 0 {
		delta, err := tree.Diff(ctx, fetch, collection, old.Body.Root, format.Root{Role: format.RoleMembers})
		return nil, nil, delta.Removed, err
	}
	result, err := tree.Edit(ctx, fetch, collection, old.Body.Root, mutations)
	if err != nil {
		return nil, nil, nil, err
	}
	actual, _, err := tree.Totals(result.Root)
	if err != nil {
		return nil, nil, nil, err
	}
	if actual != uint32(count) {
		return nil, nil, nil, invalid(format.CodeInvalid, "edited chunk member count differs")
	}
	newObjects := make(map[format.Digest]tree.Object, len(result.Objects))
	for _, object := range result.Objects {
		newObjects[object.Descriptor.Digest] = object
	}
	overlay := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if object, exists := newObjects[d.Digest]; exists {
			return object.Stored, nil
		}
		if fetch == nil {
			return nil, invalid(format.CodeInvalid, "missing member fetcher")
		}
		return fetch(ctx, d)
	}
	absolute, fits, err := inlineMembers(ctx, overlay, collection, result.Root, actual)
	if err != nil {
		return nil, nil, nil, err
	}
	if !fits {
		next := format.Membership{Field: old.Field, Value: old.Value, Count: actual, Body: format.MemberBody{Chunked: true, Root: result.Root}}
		return &next, result.Objects, result.Replaced, nil
	}
	next, objects, err := membershipFromIDs(ctx, profile, key, absolute)
	if err != nil {
		return nil, nil, nil, err
	}
	if next.Body.Chunked || len(objects) != 0 {
		return nil, nil, nil, invalid(format.CodeInvalid, "inline member probe disagrees with encoding")
	}
	// Release only parent descriptors; candidate chunks discarded by this
	// representation transition never become part of the returned delta.
	delta, err := tree.Diff(ctx, fetch, collection, old.Body.Root, format.Root{Role: format.RoleMembers})
	return &next, nil, delta.Removed, err
}
