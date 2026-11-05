package publish

import (
	"bytes"
	"context"
	"slices"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

// CheckPlan verifies the contextual public/private delta without changing the
// source store, plan counters or host. It does not produce a publication receipt.
func CheckPlan(ctx context.Context, s *state.Store, p *build.Plan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || p == nil {
		return invalid("missing store or plan")
	}
	if p.Spooled() {
		return invalid("spooled plan requires independent verification support")
	}
	e, err := checkEnvelope(ctx, s, p)
	if err == nil {
		var private privateProof
		private, err = checkPrivate(ctx, s.Fetch, p, e)
		if err == nil {
			var public publicProof
			public, err = checkPublic(ctx, s.Fetch, p, e, private)
			if err == nil {
				err = checkDelta(ctx, s.Fetch, p, e, private, public)
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	current, snapshotErr := s.Root(ctx)
	if snapshotErr != nil {
		return snapshotErr
	}
	if (current == nil) != (p.Parent == nil) || current != nil && current.Digest != p.Parent.Digest {
		return &state.Error{Code: state.CodeConflict, Message: "plan source pointer changed"}
	}
	if err != nil && state.CodeOf(err) == "" {
		return &state.Error{Code: state.CodeInvalidPlan, Message: err.Error(), Cause: err}
	}
	return err
}

func checkDelta(ctx context.Context, fetch tree.Fetch, p *build.Plan, e envelope, private privateProof, public publicProof) error {
	if p.Unchanged {
		return nil
	}
	if p.Parent != nil && len(private.Changes) == 0 && sameConfig(p.Parent.Pointer.Config, p.Pointer.Config) {
		parentHead, err := format.DecodeHead(p.ParentHead)
		if err != nil {
			return err
		}
		if sameJSON(parentHead.Client, e.head.Client) && sameJSON(append([]format.Asset{}, e.parentManifest.Assets...), append([]format.Asset{}, p.Manifest.Assets...)) {
			return invalid("changed plan has no effective document configuration or client change")
		}
	}
	added := map[format.Digest]tree.Object{}
	removed := map[format.Digest]format.Descriptor{}
	addMask, removeMask := map[format.Digest]uint8{}, map[format.Digest]uint8{}
	add := func(object tree.Object) error {
		d := object.Descriptor
		if old, exists := added[d.Digest]; exists && (old.Descriptor != d || !bytes.Equal(old.Stored, object.Stored)) {
			return invalid("derived addition identity conflicts")
		}
		added[d.Digest] = object
		return nil
	}
	remove := func(d format.Descriptor) error {
		if old, exists := removed[d.Digest]; exists && old != d {
			return invalid("derived release identity conflicts")
		}
		removed[d.Digest] = d
		return nil
	}
	cancel := func() error {
		for digest, object := range added {
			if prior, exists := removed[digest]; exists {
				if prior != object.Descriptor {
					return invalid("derived reintroduction descriptor conflicts")
				}
				delete(added, digest)
				delete(removed, digest)
			}
		}
		return nil
	}
	for _, o := range public.Objects {
		if err := add(o); err != nil {
			return err
		}
	}
	for _, d := range public.Replaced {
		if err := remove(d); err != nil {
			return err
		}
	}
	if err := add(p.ManifestObject); err != nil {
		return err
	}
	if p.Parent != nil {
		if err := remove(p.Parent.Pointer.Manifest); err != nil {
			return err
		}
	}
	for index, result := range []tree.Result{private.Docs, private.Keys, private.URLs} {
		for _, o := range result.Objects {
			if err := add(o); err != nil {
				return err
			}
			if index > 0 {
				addMask[o.Descriptor.Digest] |= 1 << uint(index-1)
			}
		}
		for _, d := range result.Replaced {
			if err := remove(d); err != nil {
				return err
			}
			if index > 0 {
				removeMask[d.Digest] |= 1 << uint(index-1)
			}
		}
	}
	if err := cancel(); err != nil {
		return err
	}
	oldKeys, oldURLs := format.Root{Role: format.RoleKeys}, format.Root{Role: format.RoleKeys}
	intervals := format.Root{Role: format.RoleIntervals}
	var revision uint64
	if p.Parent != nil {
		oldKeys = p.Parent.Pointer.Keys.Native()
		oldURLs = p.Parent.Pointer.URLs.Native()
		intervals = p.Parent.Pointer.Intervals.Native()
		revision = p.Parent.Pointer.Revision
	}
	overlay := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if o, exists := added[d.Digest]; exists {
			if o.Descriptor != d {
				return nil, invalid("derived overlay descriptor differs")
			}
			return o.Stored, nil
		}
		return fetch(ctx, d)
	}
	c := privateTree(format.RoleKeys)
	for digest, mask := range removeMask {
		d, exists := removed[digest]
		if !exists || mask == 3 {
			continue
		}
		entry, level, err := tree.Describe(ctx, fetch, c, d)
		if err != nil {
			return err
		}
		other := private.URLs.Root
		if mask == 2 {
			other = private.Keys.Root
		}
		found, err := tree.HasReference(ctx, overlay, c, other, level, entry)
		if err != nil {
			return err
		}
		if found {
			delete(removed, digest)
		}
	}
	for digest, mask := range addMask {
		object, exists := added[digest]
		if !exists || mask == 3 {
			continue
		}
		entry, level, err := tree.Describe(ctx, overlay, c, object.Descriptor)
		if err != nil {
			return err
		}
		other := oldURLs
		if mask == 2 {
			other = oldKeys
		}
		found, err := tree.HasReference(ctx, fetch, c, other, level, entry)
		if err != nil {
			return err
		}
		if found {
			delete(added, digest)
		}
	}
	targets := map[format.Digest]bool{}
	for digest := range added {
		targets[digest] = true
	}
	for digest := range removed {
		targets[digest] = false
	}
	digests := make([]format.Digest, 0, len(targets))
	for digest := range targets {
		digests = append(digests, digest)
	}
	slices.Sort(digests)
	mutations := []tree.Mutation{}
	ic := privateTree(format.RoleIntervals)
	for _, digest := range digests {
		value, found, err := privateValue(ctx, fetch, ic, intervals, format.DigestKey(digest))
		if err != nil {
			return err
		}
		row := format.IntervalRow{Digest: digest}
		if found {
			row = value.(format.IntervalRow)
			row.Intervals = slices.Clone(row.Intervals)
			for _, interval := range row.Intervals {
				if interval.Added == 0 || interval.Added > revision || interval.Released > revision {
					return invalid("published interval exceeds parent revision")
				}
			}
		}
		if targets[digest] {
			if found && row.Intervals[len(row.Intervals)-1].Released == 0 {
				return invalid("derived addition is already globally live")
			}
			row.Intervals = append(row.Intervals, format.Interval{Added: p.Pointer.Revision})
		} else {
			if !found || len(row.Intervals) == 0 || row.Intervals[len(row.Intervals)-1].Released != 0 {
				return invalid("derived release has no open interval")
			}
			row.Intervals[len(row.Intervals)-1].Released = p.Pointer.Revision
		}
		item, err := ic.Item(row)
		if err != nil {
			return err
		}
		mutations = append(mutations, tree.Mutation{Key: item.Key(), Item: &item})
	}
	result, err := tree.Edit(ctx, fetch, ic, intervals, mutations)
	if err != nil {
		return err
	}
	if !sameJSON(state.Root(result.Root), p.Pointer.Intervals) {
		return invalid("candidate interval root differs from derived membership")
	}
	for _, o := range result.Objects {
		if err := add(o); err != nil {
			return err
		}
	}
	for _, d := range result.Replaced {
		if err := remove(d); err != nil {
			return err
		}
	}
	if err := cancel(); err != nil {
		return err
	}
	if len(added) != len(e.objects) || len(removed) != len(p.Released) {
		return invalid("candidate object or release set differs from derived global delta")
	}
	for digest, expected := range added {
		actual, exists := e.objects[digest]
		if !exists || expected.Descriptor != actual.Descriptor || !bytes.Equal(expected.Stored, actual.Stored) {
			return invalid("candidate addition differs from derived canonical object")
		}
	}
	for _, actual := range p.Released {
		if expected, exists := removed[actual.Digest]; !exists || expected != actual {
			return invalid("candidate release differs from derived global delta")
		}
	}
	return nil
}
