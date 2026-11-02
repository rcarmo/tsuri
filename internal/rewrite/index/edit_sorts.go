package index

import (
	"context"
	"math"
	"slices"
	"sort"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

// SortChange replaces one assigned document's typed sort contribution.
type SortChange struct {
	ID            uint32
	Before, After []format.DocSort
}

// SortDelta contains owned roots and only newly reachable/replaced objects.
type SortDelta struct {
	Roots    []format.SortRoot
	Objects  []tree.Object
	Replaced []format.Descriptor
}

type sortFieldChange struct {
	old           *format.SortRoot
	before, after map[uint32]format.DocSort
}

func sortCollection(profile, field string, kind uint8) tree.Collection {
	return tree.Collection{Role: format.RoleSorts, Context: format.Context{Profile: profile, Field: field}, SortType: kind}
}

func collectSortChanges(ctx context.Context, profile string, roots []format.SortRoot, changes []SortChange) (map[string]*sortFieldChange, error) {
	byField := make(map[string]*sortFieldChange)
	get := func(field string) *sortFieldChange {
		if byField[field] == nil {
			byField[field] = &sortFieldChange{before: make(map[uint32]format.DocSort), after: make(map[uint32]format.DocSort)}
		}
		return byField[field]
	}
	for i, root := range roots {
		if !validName(root.Field) || root.Type > 1 || i > 0 && roots[i-1].Field >= root.Field {
			return nil, invalid(format.CodeInvalid, "sort roots must have ordered unique valid fields and types")
		}
		copy, err := tree.Edit(ctx, nil, sortCollection(profile, root.Field, root.Type), root.Root, nil)
		if err != nil {
			return nil, err
		}
		count, _, err := tree.Totals(copy.Root)
		if err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, invalid(format.CodeInvalid, "empty sort root")
		}
		owned := format.SortRoot{Field: root.Field, Type: root.Type, Root: copy.Root}
		get(root.Field).old = &owned
	}
	ids := make(map[uint32]bool, len(changes))
	for _, change := range changes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if ids[change.ID] {
			return nil, invalid(format.CodeDuplicate, "duplicate changed sort ID")
		}
		ids[change.ID] = true
		for side, rows := range [][]format.DocSort{change.Before, change.After} {
			for i, row := range rows {
				if !validName(row.Field) || i > 0 && rows[i-1].Field >= row.Field {
					return nil, invalid(format.CodeInvalid, "sort contributions must have ordered unique fields")
				}
				if _, err := sortCollection(profile, row.Field, row.Type).Item(format.SortRow{DocDelta: change.ID, Value: row.Value}); err != nil {
					return nil, err
				}
				field := get(row.Field)
				if side == 0 {
					field.before[change.ID] = row
				} else {
					field.after[change.ID] = row
				}
			}
		}
	}
	return byField, nil
}

// EditSorts routes affected fields and ID windows without scanning other rows.
func EditSorts(ctx context.Context, fetch tree.Fetch, profile string, roots []format.SortRoot, changes []SortChange) (SortDelta, error) {
	if err := ctx.Err(); err != nil {
		return SortDelta{}, err
	}
	if !validName(profile) {
		return SortDelta{}, invalid(format.CodeInvalid, "invalid sort profile")
	}
	byField, err := collectSortChanges(ctx, profile, roots, changes)
	if err != nil {
		return SortDelta{}, err
	}
	out := SortDelta{Roots: make([]format.SortRoot, 0, len(byField))}
	objects := make(map[format.Digest]tree.Object)
	replaced := make(map[format.Digest]format.Descriptor)
	for _, field := range mapKeys(byField) {
		next, delta, err := editSortField(ctx, fetch, profile, field, byField[field])
		if err != nil {
			return SortDelta{}, err
		}
		if next != nil {
			out.Roots = append(out.Roots, *next)
		}
		for _, object := range delta.Objects {
			objects[object.Descriptor.Digest] = object
		}
		for _, descriptor := range delta.Replaced {
			replaced[descriptor.Digest] = descriptor
		}
	}
	out.Objects = objectList(objects)
	out.Replaced = make([]format.Descriptor, 0, len(replaced))
	for _, descriptor := range replaced {
		out.Replaced = append(out.Replaced, descriptor)
	}
	sort.Slice(out.Replaced, func(i, j int) bool { return out.Replaced[i].Digest < out.Replaced[j].Digest })
	return out, nil
}

func editSortField(ctx context.Context, fetch tree.Fetch, profile, field string, change *sortFieldChange) (*format.SortRoot, tree.Result, error) {
	oldCount := uint32(0)
	oldKind := uint8(0)
	oldRoot := format.Root{Role: format.RoleSorts}
	if change.old != nil {
		oldKind = change.old.Type
		oldRoot = change.old.Root
		var err error
		oldCount, _, err = tree.Totals(oldRoot)
		if err != nil {
			return nil, tree.Result{}, err
		}
	}
	for _, row := range change.before {
		if change.old == nil || row.Type != oldKind {
			return nil, tree.Result{}, invalid(format.CodeInvalid, "previous sort field type differs")
		}
	}
	remaining := int64(oldCount) - int64(len(change.before))
	if remaining < 0 {
		return nil, tree.Result{}, invalid(format.CodeInvalid, "previous sort rows exceed count")
	}
	finalCount := remaining + int64(len(change.after))
	if finalCount > math.MaxUint32 {
		return nil, tree.Result{}, invalid(format.CodeOverflow, "sort count overflow")
	}
	kind := oldKind
	first := true
	for _, row := range change.after {
		if first {
			kind = row.Type
			first = false
		} else if row.Type != kind {
			return nil, tree.Result{}, ErrSortTypeConflict
		}
	}
	if remaining > 0 && len(change.after) > 0 && kind != oldKind {
		return nil, tree.Result{}, ErrSortTypeConflict
	}
	ids := make([]uint32, 0, len(change.before)+len(change.after))
	for id := range change.before {
		ids = append(ids, id)
	}
	for id := range change.after {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	oldCollection := sortCollection(profile, field, oldKind)
	collection := sortCollection(profile, field, kind)
	mutations := make([]tree.Mutation, 0, len(ids))
	for _, id := range ids {
		item, present, err := tree.Lookup(ctx, fetch, oldCollection, oldRoot, format.IDKey(id))
		if err != nil {
			return nil, tree.Result{}, err
		}
		previous, expected := change.before[id]
		if present != expected {
			return nil, tree.Result{}, invalid(format.CodeInvalid, "previous sort membership differs")
		}
		if expected {
			value, err := oldCollection.Value(item)
			if err != nil {
				return nil, tree.Result{}, err
			}
			if value.(format.SortRow).Value != previous.Value {
				return nil, tree.Result{}, invalid(format.CodeInvalid, "previous sort value differs")
			}
		}
		mutation := tree.Mutation{Key: format.IDKey(id)}
		if row, exists := change.after[id]; exists {
			value, err := collection.Item(format.SortRow{DocDelta: id, Value: row.Value})
			if err != nil {
				return nil, tree.Result{}, err
			}
			mutation.Item = &value
		}
		mutations = append(mutations, mutation)
	}
	if finalCount == 0 {
		delta, err := tree.Diff(ctx, fetch, oldCollection, oldRoot, format.Root{Role: format.RoleSorts})
		return nil, tree.Result{Replaced: delta.Removed}, err
	}
	editedRoot := oldRoot
	var removed []format.Descriptor
	if change.old != nil && kind != oldKind {
		// Every prior holder is accounted for; do not decode old rows using the
		// replacement type or retain an empty root for the previous type.
		editedRoot = format.Root{Role: format.RoleSorts}
		delta, err := tree.Diff(ctx, fetch, oldCollection, oldRoot, editedRoot)
		if err != nil {
			return nil, tree.Result{}, err
		}
		removed = delta.Removed
	}
	result, err := tree.Edit(ctx, fetch, collection, editedRoot, mutations)
	if err != nil {
		return nil, tree.Result{}, err
	}
	actual, _, err := tree.Totals(result.Root)
	if err != nil {
		return nil, tree.Result{}, err
	}
	if int64(actual) != finalCount {
		return nil, tree.Result{}, invalid(format.CodeInvalid, "edited sort count differs")
	}
	result.Replaced = append(result.Replaced, removed...)
	return &format.SortRoot{Field: field, Type: kind, Root: result.Root}, result, nil
}
