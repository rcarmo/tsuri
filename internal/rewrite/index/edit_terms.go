package index

import (
	"context"
	"math"
	"slices"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

// FieldChange replaces or removes one document's contribution to a field.
// Before lists its previous retrieval keys; a nil After removes the field.
type FieldChange struct {
	ID     uint32
	Before []string
	After  *analysis.Analysis
}

type fieldTermChange struct {
	before map[uint32]bool
	after  map[uint32]*termDocument
}

func termChanges(ctx context.Context, profile string, changes []FieldChange) (map[string]*fieldTermChange, error) {
	ids := make(map[uint32]bool, len(changes))
	documents := make([]FieldDocument, 0, len(changes))
	byKey := make(map[string]*fieldTermChange)
	get := func(key string) *fieldTermChange {
		if byKey[key] == nil {
			byKey[key] = &fieldTermChange{before: make(map[uint32]bool), after: make(map[uint32]*termDocument)}
		}
		return byKey[key]
	}
	for _, change := range changes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if ids[change.ID] {
			return nil, invalid(format.CodeDuplicate, "duplicate changed document ID")
		}
		ids[change.ID] = true
		for i, key := range change.Before {
			if !validName(key) || i > 0 && change.Before[i-1] >= key {
				return nil, invalid(format.CodeInvalid, "previous field keys must be ordered unique names")
			}
			get(key).before[change.ID] = true
		}
		if change.After != nil {
			documents = append(documents, FieldDocument{ID: change.ID, Analysis: *change.After})
		}
	}
	groups, err := collectFieldTerms(ctx, profile, documents)
	if err != nil {
		return nil, err
	}
	for key, group := range groups {
		get(key).after = group.documents
	}
	return byKey, nil
}

// EditTerms returns the reachable terms/postings delta, not a complete closure.
func EditTerms(ctx context.Context, fetch tree.Fetch, profile, field string, root format.Root, changes []FieldChange) (tree.Result, error) {
	if err := ctx.Err(); err != nil {
		return tree.Result{}, err
	}
	if !validName(profile) || !validName(field) {
		return tree.Result{}, invalid(format.CodeInvalid, "invalid field context")
	}
	collection := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: field}}
	byKey, err := termChanges(ctx, profile, changes)
	if err != nil {
		return tree.Result{}, err
	}
	mutations := make([]tree.Mutation, 0, len(byKey))
	objects := make(map[format.Digest]tree.Object)
	replaced := make(map[format.Digest]format.Descriptor)
	for _, key := range mapKeys(byKey) {
		item, exists, err := tree.Lookup(ctx, fetch, collection, root, format.TextKey(key))
		if err != nil {
			return tree.Result{}, err
		}
		old := format.Term{Key: key}
		if exists {
			value, err := collection.Value(item)
			if err != nil {
				return tree.Result{}, err
			}
			old = value.(format.Term)
		}
		next, added, removed, err := editFieldTerm(ctx, fetch, profile, field, old, byKey[key])
		if err != nil {
			return tree.Result{}, err
		}
		mutation := tree.Mutation{Key: format.TextKey(key)}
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

func editedIDs(change *fieldTermChange) []uint32 {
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

func editFieldTerm(ctx context.Context, fetch tree.Fetch, profile, field string, old format.Term, change *fieldTermChange) (*format.Term, []tree.Object, []format.Descriptor, error) {
	count := int64(old.DF) - int64(len(change.before)) + int64(len(change.after))
	if count < 0 {
		return nil, nil, nil, invalid(format.CodeInvalid, "previous postings exceed term df")
	}
	if count > math.MaxUint32 {
		return nil, nil, nil, invalid(format.CodeOverflow, "term df overflow")
	}
	if !old.Body.Chunked {
		rows := make(map[uint32]format.Posting)
		var id uint32
		for _, posting := range old.Body.Postings {
			id += posting.DocDelta
			posting.DocDelta = id
			rows[id] = posting
		}
		for _, id := range editedIDs(change) {
			_, present := rows[id]
			if present != change.before[id] {
				return nil, nil, nil, invalid(format.CodeInvalid, "previous posting membership differs")
			}
			if doc := change.after[id]; doc != nil {
				posting, err := assemblePosting(id, doc)
				if err != nil {
					return nil, nil, nil, err
				}
				rows[id] = posting
			} else {
				delete(rows, id)
			}
		}
		if int64(len(rows)) != count {
			return nil, nil, nil, invalid(format.CodeInvalid, "edited inline df differs")
		}
		if count == 0 {
			return nil, nil, nil, nil
		}
		ids := make([]uint32, 0, len(rows))
		for id := range rows {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		postings := make([]format.Posting, 0, len(ids))
		for _, id := range ids {
			postings = append(postings, rows[id])
		}
		term, objects, err := termFromPostings(ctx, profile, field, old.Key, postings)
		return &term, objects, nil, err
	}
	collection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: field, Key: old.Key}}
	mutations := make([]tree.Mutation, 0, len(change.before)+len(change.after))
	for _, id := range editedIDs(change) {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		_, present, err := tree.Lookup(ctx, fetch, collection, old.Body.Root, format.IDKey(id))
		if err != nil {
			return nil, nil, nil, err
		}
		if present != change.before[id] {
			return nil, nil, nil, invalid(format.CodeInvalid, "previous posting membership differs")
		}
		mutation := tree.Mutation{Key: format.IDKey(id)}
		if doc := change.after[id]; doc != nil {
			posting, err := assemblePosting(id, doc)
			if err != nil {
				return nil, nil, nil, err
			}
			row, err := collection.Item(posting)
			if err != nil {
				return nil, nil, nil, err
			}
			mutation.Item = &row
		}
		mutations = append(mutations, mutation)
	}
	if count == 0 {
		delta, err := tree.Diff(ctx, fetch, collection, old.Body.Root, format.Root{Role: format.RolePostings})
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
		return nil, nil, nil, invalid(format.CodeInvalid, "edited chunk df differs")
	}
	newObjects := make(map[format.Digest]tree.Object, len(result.Objects))
	for _, object := range result.Objects {
		newObjects[object.Descriptor.Digest] = object
	}
	overlay := func(ctx context.Context, descriptor format.Descriptor) ([]byte, error) {
		if object, exists := newObjects[descriptor.Digest]; exists {
			return object.Stored, nil
		}
		if fetch == nil {
			return nil, invalid(format.CodeInvalid, "missing posting fetcher")
		}
		return fetch(ctx, descriptor)
	}
	postings, fits, err := inlinePostings(ctx, overlay, collection, result.Root, actual)
	if err != nil {
		return nil, nil, nil, err
	}
	if !fits {
		term := format.Term{Key: old.Key, DF: actual, Body: format.PostingBody{Chunked: true, Root: result.Root}}
		return &term, result.Objects, result.Replaced, nil
	}
	term, objects, err := termFromPostings(ctx, profile, field, old.Key, postings)
	if err != nil {
		return nil, nil, nil, err
	}
	if term.Body.Chunked || len(objects) != 0 {
		return nil, nil, nil, invalid(format.CodeInvalid, "inline probe disagrees with body encoding")
	}
	// Candidate chunks disappear when the body becomes inline. Only parent
	// descriptors are released; transient candidate objects are never emitted.
	delta, err := tree.Diff(ctx, fetch, collection, old.Body.Root, format.Root{Role: format.RolePostings})
	return &term, nil, delta.Removed, err
}

// cborWidth is the byte width of a uint32 or a definite array's length header.
func cborWidth(value uint32) int {
	switch {
	case value < 24:
		return 1
	case value <= math.MaxUint8:
		return 2
	case value <= math.MaxUint16:
		return 3
	default:
		return 5
	}
}

func inlinePostings(ctx context.Context, fetch tree.Fetch, collection tree.Collection, root format.Root, count uint32) ([]format.Posting, bool, error) {
	// Even one byte per posting cannot fit; no chunk needs probing.
	if uint64(count)+uint64(2+cborWidth(count)) > tree.InlineLimit {
		return nil, false, nil
	}
	size := 2 + cborWidth(count) // [0, [posting...]]
	postings := make([]format.Posting, 0)
	var previous uint32
	fits := true
	err := tree.Walk(ctx, fetch, collection, root, nil, func(item tree.Item) (bool, error) {
		id := item.Key().ID
		size += len(item.CBOR()) - cborWidth(id) + cborWidth(id-previous)
		if size > tree.InlineLimit {
			fits = false
			return false, nil
		}
		value, err := collection.Value(item)
		if err != nil {
			return false, err
		}
		postings = append(postings, value.(format.Posting))
		previous = id
		return true, nil
	})
	if err != nil {
		return nil, false, err
	}
	if fits && uint64(len(postings)) != uint64(count) {
		return nil, false, invalid(format.CodeInvalid, "inline probe count differs")
	}
	return postings, fits, nil
}
