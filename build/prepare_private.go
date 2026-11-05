package build

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/internal/documentrecord"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

func editPrivate(ctx context.Context, fetch tree.Fetch, p *Plan, base state.Pointer, edits []documentEdit, records []format.DocRecord, recordSpool *documentrecord.Spool, urls []tree.Mutation, public []tree.Object, released []format.Descriptor) error {
	dc, kc := privateCollection(format.RoleDocs), privateCollection(format.RoleKeys)
	rows := map[uint32]format.DocRecord{}
	for _, row := range records {
		rows[row.DocID] = row
	}
	docs, keys := []tree.Mutation{}, []tree.Mutation{}
	for _, edit := range edits {
		if recordSpool == nil {
			m := tree.Mutation{Key: format.IDKey(edit.ID)}
			if edit.After != nil {
				row, ok := rows[edit.ID]
				if !ok {
					return invalid("missing composed private record")
				}
				item, err := dc.Item(row)
				if err != nil {
					return err
				}
				m.Item = &item
			}
			docs = append(docs, m)
		}
		if edit.After == nil {
			keys = append(keys, tree.Mutation{Key: format.TextKey(edit.Before.SourceKey)})
		} else if edit.Before == nil {
			item, err := kc.Item(format.KeyRow{SourceKey: edit.After.SourceKey, DocID: edit.ID})
			if err != nil {
				return err
			}
			keys = append(keys, tree.Mutation{Key: item.Key(), Item: &item})
		}
	}
	sortMutations(docs)
	sortMutations(keys)
	var dr tree.Result
	var err error
	if recordSpool == nil {
		dr, err = tree.Edit(ctx, fetch, dc, base.Docs.Native(), docs)
	} else {
		if base.Docs.Native().Level != 0 {
			return invalid("document record spool requires an empty parent")
		}
		var next func() (tree.Item, bool, error)
		var closeSource func() error
		next, closeSource, err = recordSpool.Source(ctx)
		if err == nil {
			dr.Root, err = tree.BuildStream(ctx, dc, next, func(object tree.Object) error {
				dr.Objects = append(dr.Objects, object)
				return nil
			})
			err = errors.Join(err, closeSource())
		}
	}
	if err != nil {
		return err
	}
	kr, err := tree.Edit(ctx, fetch, kc, base.Keys.Native(), keys)
	if err != nil {
		return err
	}
	ur, err := tree.Edit(ctx, fetch, kc, base.URLs.Native(), urls)
	if err != nil {
		return err
	}
	p.Pointer.Docs = state.Root(dr.Root)
	p.Pointer.Keys = state.Root(kr.Root)
	p.Pointer.URLs = state.Root(ur.Root)
	added := map[format.Digest]tree.Object{}
	removed := map[format.Digest]format.Descriptor{}
	isPrivate := map[format.Digest]bool{}
	addRoots, removeRoots := map[format.Digest]uint8{}, map[format.Digest]uint8{}
	add := func(o tree.Object, private bool) error {
		d := o.Descriptor
		if old, ok := added[d.Digest]; ok && (old.Descriptor != d || !bytes.Equal(old.Stored, o.Stored)) {
			return corruptPlan("conflicting added object")
		}
		added[d.Digest] = o
		isPrivate[d.Digest] = private
		return nil
	}
	remove := func(d format.Descriptor) error {
		if old, ok := removed[d.Digest]; ok && old != d {
			return corruptPlan("conflicting released descriptor")
		}
		removed[d.Digest] = d
		return nil
	}
	for _, o := range public {
		if descriptor, installed := p.installed[o.Descriptor.Digest]; installed {
			if descriptor != o.Descriptor {
				return corruptPlan("installed public descriptor differs")
			}
			stored, e := fetch(ctx, descriptor)
			if e != nil {
				return e
			}
			if len(o.Stored) != 0 && !bytes.Equal(o.Stored, stored) {
				return corruptPlan("installed public bytes differ")
			}
			o.Stored = stored
		}
		if err = add(o, false); err != nil {
			return err
		}
	}
	for _, d := range released {
		if err = remove(d); err != nil {
			return err
		}
	}
	for i, result := range []tree.Result{dr, kr, ur} {
		for _, o := range result.Objects {
			if err = add(o, true); err != nil {
				return err
			}
			if i > 0 {
				addRoots[o.Descriptor.Digest] |= 1 << uint(i-1)
			}
		}
		for _, d := range result.Replaced {
			if err = remove(d); err != nil {
				return err
			}
			if i > 0 {
				removeRoots[d.Digest] |= 1 << uint(i-1)
			}
		}
	}
	for d, o := range added {
		if old, ok := removed[d]; ok {
			if old != o.Descriptor {
				return corruptPlan("addition and release descriptors differ")
			}
			delete(added, d)
			delete(removed, d)
		}
	}
	// Presence in either root protects the global object. Candidate nodes are
	// read from memory; only source fetches contribute to physical read counts.
	quiet := tree.Observe(ctx, tree.Observer{})
	sourceFetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		raw, e := fetch(ctx, d)
		if e == nil {
			p.Counters.ObjectsRead["keys"]++
		}
		return raw, e
	}
	overlay := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if o, ok := added[d.Digest]; ok {
			if o.Descriptor != d {
				return nil, corruptPlan("overlay descriptor differs")
			}
			return o.Stored, nil
		}
		return sourceFetch(ctx, d)
	}
	for digest, mask := range removeRoots {
		d, exists := removed[digest]
		if !exists || mask == 3 {
			continue
		}
		entry, level, e := lookupReference(ctx, sourceFetch, d, base.Keys.Native(), base.URLs.Native())
		if e != nil {
			return e
		}
		other := ur.Root
		if mask == 2 {
			other = kr.Root
		}
		found, e := tree.HasReference(quiet, overlay, kc, other, level, entry)
		if e != nil {
			return e
		}
		if found {
			delete(removed, digest)
		}
	}
	for digest, mask := range addRoots {
		o, exists := added[digest]
		if !exists || mask == 3 {
			continue
		}
		entry, level, e := lookupReference(ctx, func(context.Context, format.Descriptor) ([]byte, error) { return o.Stored, nil }, o.Descriptor)
		if e != nil {
			return e
		}
		other := base.URLs.Native()
		if mask == 2 {
			other = base.Keys.Native()
		}
		found, e := tree.HasReference(quiet, sourceFetch, kc, other, level, entry)
		if e != nil {
			return e
		}
		if found {
			delete(added, digest)
		}
	}
	intervalChanges := []tree.Mutation{}
	ic := privateCollection(format.RoleIntervals)
	targets := map[format.Digest]bool{}
	for d := range added {
		targets[d] = true
	}
	for d := range removed {
		targets[d] = false
	}
	digests := make([]format.Digest, 0, len(targets))
	for d := range targets {
		digests = append(digests, d)
	}
	slices.Sort(digests)
	for _, digest := range digests {
		value, found, e := lookupPrivate(ctx, fetch, ic, base.Intervals.Native(), format.DigestKey(digest))
		if e != nil {
			return e
		}
		row := format.IntervalRow{Digest: digest}
		if found {
			row = value.(format.IntervalRow)
			row.Intervals = slices.Clone(row.Intervals)
			for _, in := range row.Intervals {
				if in.Added == 0 || in.Added > base.Revision || in.Released > base.Revision {
					return corruptPlan("interval exceeds parent revision")
				}
			}
		}
		if targets[digest] {
			if found && row.Intervals[len(row.Intervals)-1].Released == 0 {
				return corruptPlan("added object already has a live interval")
			}
			row.Intervals = append(row.Intervals, format.Interval{Added: p.Pointer.Revision})
		} else {
			if !found || len(row.Intervals) == 0 || row.Intervals[len(row.Intervals)-1].Released != 0 {
				return corruptPlan("released object has no live interval")
			}
			row.Intervals[len(row.Intervals)-1].Released = p.Pointer.Revision
		}
		item, e := ic.Item(row)
		if e != nil {
			return e
		}
		intervalChanges = append(intervalChanges, tree.Mutation{Key: item.Key(), Item: &item})
	}
	ir, err := tree.Edit(ctx, fetch, ic, base.Intervals.Native(), intervalChanges)
	if err != nil {
		return err
	}
	p.Pointer.Intervals = state.Root(ir.Root)
	for _, o := range ir.Objects {
		if err = add(o, true); err != nil {
			return err
		}
	}
	for _, d := range ir.Replaced {
		if err = remove(d); err != nil {
			return err
		}
	}
	for digest, o := range added {
		if isPrivate[digest] {
			p.Private = append(p.Private, o)
		} else {
			p.Public = append(p.Public, o)
		}
	}
	for _, d := range removed {
		p.Released = append(p.Released, d)
	}
	sortObjects(p.Public)
	sortObjects(p.Private)
	slices.SortFunc(p.Released, func(a, b format.Descriptor) int { return strings.Compare(string(a.Digest), string(b.Digest)) })
	return nil
}
func sortMutations(m []tree.Mutation) {
	slices.SortFunc(m, func(a, b tree.Mutation) int { return format.Compare(a.Key, b.Key) })
}
func lookupReference(ctx context.Context, fetch tree.Fetch, d format.Descriptor, roots ...format.Root) (format.Entry, uint8, error) {
	for _, root := range roots {
		for _, entry := range root.Entries {
			if entry.Child.Digest == d.Digest {
				if entry.Child != d {
					return format.Entry{}, 0, corruptPlan("reference descriptor differs")
				}
				return entry, root.Level - 1, nil
			}
		}
	}
	// The caller meters this fetch explicitly; suppress the tree observer.
	return tree.Describe(tree.Observe(ctx, tree.Observer{}), fetch, privateCollection(format.RoleKeys), d)
}
