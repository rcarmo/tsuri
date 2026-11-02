package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func hashBytes(b []byte) format.Digest { return format.Digest(fmt.Sprintf("%x", sha256.Sum256(b))) }
func headBytes(d format.Descriptor, client *format.FileRef) ([]byte, error) {
	return format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}, Client: client})
}
func snapshotBundle(input *ClientBundle) (*ClientBundle, error) {
	if input == nil {
		return nil, nil
	}
	bundle := &ClientBundle{Entry: input.Entry}
	seen := map[string]bool{}
	for _, f := range input.Files {
		if !strings.HasPrefix(f.Path, "client/") || len(f.Bytes) == 0 || uint64(len(f.Bytes)) > math.MaxUint32 || seen[f.Path] {
			return nil, invalid("invalid client file")
		}
		seen[f.Path] = true
		bundle.Files = append(bundle.Files, index.AssetFile{Path: f.Path, Bytes: bytes.Clone(f.Bytes)})
	}
	slices.SortFunc(bundle.Files, func(a, b index.AssetFile) int { return strings.Compare(a.Path, b.Path) })
	assets, client := bundleAssets(bundle)
	m := format.Manifest{Lineage: "validation", Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking, Assets: assets, Profiles: []format.Profile{}}
	if err := m.Validate(); err != nil {
		return nil, invalid("invalid asset declarations")
	}
	if bundle.Entry != "" && client == nil {
		return nil, invalid("client entry not declared")
	}
	// A real canonical descriptor permits head validation before source mutation.
	_, d, err := format.Encode(m)
	if err != nil {
		return nil, err
	}
	if _, err = headBytes(d, client); err != nil {
		return nil, invalid("invalid client entry")
	}
	return bundle, nil
}
func bundleAssets(b *ClientBundle) ([]format.Asset, *format.FileRef) {
	assets := []format.Asset{}
	var entry *format.FileRef
	for _, f := range b.Files {
		a := format.Asset{Path: f.Path, Digest: hashBytes(f.Bytes), Size: uint32(len(f.Bytes))}
		assets = append(assets, a)
		if f.Path == b.Entry {
			entry = &format.FileRef{Path: a.Path, Digest: a.Digest, Size: a.Size}
		}
	}
	return assets, entry
}
func parentGeneration(ctx context.Context, s *state.Store, parent *state.Snapshot, p *Plan) (*format.Manifest, *format.FileRef, error) {
	if parent == nil {
		return nil, nil, nil
	}
	raw, err := s.Fetch(ctx, parent.Pointer.Manifest)
	if err != nil {
		return nil, nil, err
	}
	p.Counters.ObjectsRead["manifest"]++
	p.ManifestObject = tree.Object{Descriptor: parent.Pointer.Manifest, Stored: raw}
	record, err := format.DecodeRecord(raw, parent.Pointer.Manifest, format.Context{})
	if err != nil {
		return nil, nil, err
	}
	m, ok := record.(*format.Manifest)
	if !ok || m.Lineage != parent.Pointer.Lineage || m.Revision != parent.Pointer.Revision || m.Analyser != parent.Pointer.Analyser {
		return nil, nil, corruptPlan("parent manifest identity differs")
	}
	choices := []*format.FileRef{nil}
	for _, a := range m.Assets {
		choices = append(choices, &format.FileRef{Path: a.Path, Digest: a.Digest, Size: a.Size})
	}
	for _, client := range choices {
		head, err := headBytes(parent.Pointer.Manifest, client)
		if err == nil && hashBytes(head) == parent.Pointer.HeadTag {
			p.ParentHead = head
			return m, client, nil
		}
	}
	return nil, nil, corruptPlan("parent head tag does not match its manifest and declared entries")
}
func roleName(r format.Role) string {
	return map[format.Role]string{format.RoleTerms: "terms", format.RolePostings: "postings", format.RoleFilters: "filters", format.RoleMembers: "members", format.RoleStats: "stats", format.RoleValues: "values", format.RoleSorts: "sorts", format.RoleDocs: "docs", format.RoleKeys: "keys", format.RoleIntervals: "intervals"}[r]
}
func recordRole(record format.Record, d format.Descriptor) string {
	if n, ok := record.(*format.Node); ok {
		return roleName(n.Role)
	}
	switch d.Kind {
	case format.KindManifest:
		return "manifest"
	case format.KindFragment:
		return "fragment"
	default:
		for _, r := range []format.Role{format.RoleTerms, format.RolePostings, format.RoleFilters, format.RoleMembers, format.RoleStats, format.RoleValues, format.RoleSorts, format.RoleDocs, format.RoleKeys, format.RoleIntervals} {
			if r.LeafKind() == d.Kind {
				return roleName(r)
			}
		}
	}
	return ""
}
func objectRole(o tree.Object) (string, error) {
	r, e := format.DecodeRecord(o.Stored, o.Descriptor, format.Context{Private: true})
	if e != nil {
		return "", e
	}
	name := recordRole(r, o.Descriptor)
	if name == "" {
		return "", invalid("unknown object role")
	}
	return name, nil
}
func privateCollection(role format.Role) tree.Collection {
	return tree.Collection{Role: role, Context: format.Context{Private: true}}
}
func lookupPrivate(ctx context.Context, fetch tree.Fetch, c tree.Collection, root format.Root, key format.Key) (any, bool, error) {
	item, found, err := tree.Lookup(ctx, fetch, c, root, key)
	if err != nil || !found {
		return nil, found, err
	}
	value, err := c.Value(item)
	return value, true, err
}

// Reader overlays caller-visible plan objects on the immutable source snapshot.
func (p *Plan) Reader() tree.Fetch {
	objects := map[format.Digest]tree.Object{}
	var conflict error
	for _, list := range [][]tree.Object{p.Public, p.Private} {
		for _, o := range list {
			if old, ok := objects[o.Descriptor.Digest]; ok && (old.Descriptor != o.Descriptor || !bytes.Equal(old.Stored, o.Stored)) {
				conflict = invalid("conflicting plan object")
			}
			objects[o.Descriptor.Digest] = o
		}
	}
	return func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		if conflict != nil {
			return nil, conflict
		}
		if o, ok := objects[d.Digest]; ok {
			if o.Descriptor != d {
				return nil, invalid("plan descriptor differs")
			}
			return bytes.Clone(o.Stored), nil
		}
		if p.source == nil {
			return nil, invalid("plan has no source reader")
		}
		return p.source.Fetch(ctx, d)
	}
}

// Output materialises the complete public closure on demand. Inherited asset
// bytes must be supplied; Prepare never fetches public client files.
func (p *Plan) Output(ctx context.Context, assets []index.AssetFile) (*index.Output, error) {
	h, e := format.DecodeHead(p.Head)
	if e != nil {
		return nil, e
	}
	d := p.ManifestObject.Descriptor
	if h.Manifest.Path != d.Path() || h.Manifest.Digest != d.Digest || h.Manifest.Size != d.StoredSize {
		return nil, invalid("plan head differs from manifest")
	}
	objects, e := collectPublic(ctx, p.Reader(), []format.Descriptor{d}, false, nil)
	if e != nil {
		return nil, e
	}
	return index.NewOutput(ctx, index.GenerationResult{Manifest: p.Manifest, ManifestObject: p.ManifestObject, Objects: objects}, h.Client, assets)
}
func collectPublic(ctx context.Context, fetch tree.Fetch, queue []format.Descriptor, skipFragments bool, count *Counters) ([]tree.Object, error) {
	seen := map[format.Digest]format.Descriptor{}
	objects := []tree.Object{}
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		d := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if old, ok := seen[d.Digest]; ok {
			if old != d {
				return nil, corruptPlan("conflicting closure descriptor")
			}
			continue
		}
		seen[d.Digest] = d
		if skipFragments && d.Kind == format.KindFragment {
			objects = append(objects, tree.Object{Descriptor: d})
			continue
		}
		raw, err := fetch(ctx, d)
		if err != nil {
			return nil, err
		}
		record, err := format.DecodeRecord(raw, d, format.Context{})
		if err != nil {
			return nil, err
		}
		if count != nil {
			count.ObjectsRead[recordRole(record, d)]++
		}
		refs, err := index.PublicReferences(record)
		if err != nil {
			return nil, err
		}
		queue = append(queue, refs...)
		objects = append(objects, tree.Object{Descriptor: d, Stored: raw})
	}
	slices.SortFunc(objects, func(a, b tree.Object) int {
		return strings.Compare(string(a.Descriptor.Digest), string(b.Descriptor.Digest))
	})
	return objects, nil
}
