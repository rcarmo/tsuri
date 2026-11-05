package publish

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/tree"
)

type nativeFetcher func(context.Context, string, int64) ([]byte, error)

func (f nativeFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	return f(ctx, path, limit)
}

type statsIdentity struct {
	profile string
	fields  int
	root    [32]byte
}

func statsRootIdentity(p format.Profile) (statsIdentity, error) {
	raw, err := json.Marshal(p.Stats)
	if err != nil {
		return statsIdentity{}, err
	}
	return statsIdentity{profile: p.Name, fields: len(p.Fields), root: sha256.Sum256(raw)}, nil
}

type nativeAudit struct {
	old           format.Manifest
	fetch         tree.Fetch
	statsLookups  map[statsIdentity]*tree.StatsLookup
	valuesLookups map[statsIdentity]*tree.ValuesLookup
}

func nativeFailure(message string) error { return protocolError("verification", message, nil) }

// VerifyCandidate checks changed public contexts through the native engine. It
// needs only the candidate and its retained parent, so recovery uses the same
// callback without retaining the preparation plan or acquiring the store lock.
func VerifyCandidate(ctx context.Context, candidate Candidate) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if candidate.Read == nil || candidate.Fetch == nil {
		return nativeFailure("candidate readers are missing")
	}
	if _, err := format.EncodeHead(candidate.Head); err != nil {
		return err
	}
	read := nativeFetcher(func(ctx context.Context, path string, limit int64) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if limit < 0 || limit > math.MaxUint32 {
			return nil, nativeFailure("invalid native read limit")
		}
		raw, err := candidate.Read(ctx, path, uint32(limit))
		if err != nil {
			return nil, err
		}
		if int64(len(raw)) > limit {
			return nil, nativeFailure("native response exceeds limit")
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		return raw, nil
	})
	if _, err := search.OpenManifest(ctx, read, candidate.Head.Manifest); err != nil {
		return err
	}
	raw, err := read.Fetch(ctx, candidate.Head.Manifest.Path, int64(candidate.Head.Manifest.Size))
	if err != nil {
		return err
	}
	manifest, err := format.DecodeManifest(candidate.Head.Manifest, raw)
	if err != nil {
		return err
	}
	expected, err := format.CanonicalCBOR(candidate.Manifest)
	if err != nil {
		return err
	}
	actual, err := format.CanonicalCBOR(*manifest)
	if err != nil {
		return err
	}
	if !bytes.Equal(actual, expected) {
		return nativeFailure("candidate manifest model differs from hosted bytes")
	}
	if candidate.Head.Client != nil {
		found := false
		for _, asset := range manifest.Assets {
			if asset.Path == candidate.Head.Client.Path && asset.Digest == candidate.Head.Client.Digest && asset.Size == candidate.Head.Client.Size {
				found = true
				break
			}
		}
		if !found {
			return nativeFailure("candidate client is absent from manifest assets")
		}
	}
	a := nativeAudit{}
	if candidate.Parent != nil {
		if _, err = format.EncodeHead(*candidate.Parent); err != nil {
			return err
		}
		ref := candidate.Parent.Manifest
		raw, err := read.Fetch(ctx, ref.Path, int64(ref.Size))
		if err != nil {
			return err
		}
		parent, err := format.DecodeManifest(ref, raw)
		if err != nil {
			return err
		}
		if parent.Lineage != manifest.Lineage || parent.Revision+1 != manifest.Revision {
			return nativeFailure("candidate parent identity differs")
		}
		a.old = *parent
	} else if manifest.Revision != 1 {
		return nativeFailure("initial candidate revision differs")
	}
	// This raw cache is operation-local and bounded independently of corpus
	// size. Tree readers still check referencing contexts. The separate point
	// lookups retain bounded, fully contextualised statistics/values leaves.
	const budget = 8 << 20
	cache := map[format.Descriptor][]byte{}
	used := 0
	a.fetch = func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if b, ok := cache[d]; ok {
			return b, nil
		}
		if err := d.Validate(false); err != nil {
			return nil, err
		}
		b, err := candidate.Fetch(ctx, d)
		if err != nil {
			return nil, err
		}
		if _, err = format.DecodeRecord(b, d, format.Context{}); err != nil {
			return nil, err
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if len(b) <= budget {
			if used+len(b) > budget {
				cache = map[format.Descriptor][]byte{}
				used = 0
			}
			b = bytes.Clone(b)
			cache[d] = b
			used += len(b)
		}
		return b, nil
	}
	oldAssets := map[string]format.Asset{}
	for _, asset := range a.old.Assets {
		oldAssets[asset.Path] = asset
	}
	for _, asset := range manifest.Assets {
		if oldAssets[asset.Path] == asset {
			continue
		}
		raw, err := read.Fetch(ctx, asset.Path, int64(asset.Size))
		if err != nil {
			return err
		}
		if len(raw) != int(asset.Size) || format.Digest(fmt.Sprintf("%x", sha256.Sum256(raw))) != asset.Digest {
			return nativeFailure("candidate asset differs")
		}
	}
	for _, p := range manifest.Profiles {
		old := format.Profile{Name: p.Name}
		for _, previous := range a.old.Profiles {
			if previous.Name == p.Name {
				old = previous
				break
			}
		}
		if err = a.profile(ctx, old, p); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func emptyNative(role format.Role) format.Root {
	return format.Root{Role: role, Entries: []format.Entry{}}
}
func nativeRoot(root format.Root, role format.Role) format.Root {
	if root.Role == 0 {
		return emptyNative(role)
	}
	return root
}
func nativeCollection(role format.Role, p format.Profile) tree.Collection {
	return tree.Collection{Role: role, Context: format.Context{Profile: p.Name}, FieldCount: uint32(len(p.Fields))}
}

// changed verifies additions against their exact parent metadata. Only added
// leaves are visited; equal descendants are not decoded by Diff/HasReference.
func (a *nativeAudit) changed(ctx context.Context, c tree.Collection, old, next format.Root, visit func(any) error) error {
	old = nativeRoot(old, c.Role)
	next = nativeRoot(next, c.Role)
	delta, err := tree.Diff(ctx, a.fetch, c, old, next)
	if err != nil {
		return err
	}
	for _, d := range delta.Added {
		entry, level, err := tree.Describe(ctx, a.fetch, c, d)
		if err != nil {
			return err
		}
		found, err := tree.HasReference(ctx, a.fetch, c, next, level, entry)
		if err != nil {
			return err
		}
		if !found {
			return nativeFailure("public addition is outside candidate context")
		}
		if level != 0 {
			continue
		}
		root := format.Root{Role: c.Role, Level: 1, Entries: []format.Entry{entry}}
		if err = tree.Walk(ctx, a.fetch, c, root, nil, func(item tree.Item) (bool, error) {
			v, err := c.Value(item)
			if err != nil {
				return false, err
			}
			return true, visit(v)
		}); err != nil {
			return err
		}
	}
	return nil
}
func (a *nativeAudit) lookup(ctx context.Context, c tree.Collection, root format.Root, key format.Key) (any, bool, error) {
	if c.Role == format.RoleValues {
		root = nativeRoot(root, c.Role)
		raw, err := json.Marshal(root)
		if err != nil {
			return nil, false, err
		}
		identity := statsIdentity{profile: c.Context.Profile, root: sha256.Sum256(raw)}
		if a.valuesLookups == nil {
			a.valuesLookups = make(map[statsIdentity]*tree.ValuesLookup)
		}
		lookup := a.valuesLookups[identity]
		if lookup == nil {
			lookup, err = tree.NewValuesLookup(ctx, a.fetch, c, root)
			if err != nil {
				return nil, false, err
			}
			if len(a.valuesLookups) >= 8 {
				clear(a.valuesLookups)
			}
			a.valuesLookups[identity] = lookup
		}
		row, ok, err := lookup.Lookup(ctx, key.ID)
		return row, ok, err
	}
	item, ok, err := tree.Lookup(ctx, a.fetch, c, nativeRoot(root, c.Role), key)
	if err != nil || !ok {
		return nil, ok, err
	}
	v, err := c.Value(item)
	return v, err == nil, err
}
func (a *nativeAudit) stats(ctx context.Context, p format.Profile, id uint32) (format.StatRow, error) {
	if err := ctx.Err(); err != nil {
		return format.StatRow{}, err
	}
	identity, err := statsRootIdentity(p)
	if err != nil {
		return format.StatRow{}, err
	}
	if a.statsLookups == nil {
		a.statsLookups = make(map[statsIdentity]*tree.StatsLookup)
	}
	lookup := a.statsLookups[identity]
	if lookup == nil {
		lookup, err = tree.NewStatsLookup(ctx, a.fetch, nativeCollection(format.RoleStats, p), p.Stats)
		if err != nil {
			return format.StatRow{}, err
		}
		if len(a.statsLookups) >= 8 {
			clear(a.statsLookups)
		}
		a.statsLookups[identity] = lookup
	}
	row, ok, err := lookup.Lookup(ctx, id)
	if err != nil {
		return format.StatRow{}, err
	}
	if !ok {
		return format.StatRow{}, nativeFailure("candidate ID has no statistics")
	}
	return row, nil
}
func (a *nativeAudit) posting(ctx context.Context, p format.Profile, field int, row format.Posting) error {
	stats, err := a.stats(ctx, p, row.DocDelta)
	if err != nil {
		return err
	}
	for _, w := range stats.Fields {
		if int(w.Field) == field && w.Words == row.WordCount {
			return nil
		}
	}
	return nativeFailure("posting length differs from candidate statistics")
}

// pages checks every page row that differs from the parent against the
// candidate values; validation already ties the table length to the profile.
func (a *nativeAudit) pages(ctx context.Context, old, p format.Profile) error {
	values := nativeCollection(format.RoleValues, p)
	i := 0
	for _, page := range p.Pages {
		for i < len(old.Pages) && old.Pages[i].ID < page.ID {
			i++
		}
		if i < len(old.Pages) && old.Pages[i] == page {
			continue
		}
		v, ok, err := a.lookup(ctx, values, p.Values, format.IDKey(page.ID))
		if err != nil {
			return err
		}
		if !ok || v.(format.ValueRow).Fragment != page.Fragment() {
			return nativeFailure("candidate page differs from values")
		}
	}
	return nil
}
func (a *nativeAudit) profile(ctx context.Context, old, p format.Profile) error {
	stats := nativeCollection(format.RoleStats, p)
	oldStats := old.Stats
	if len(old.Fields) != len(p.Fields) {
		oldStats = emptyNative(format.RoleStats)
	}
	count, totals, err := tree.Totals(p.Stats)
	if err != nil {
		return err
	}
	if count != p.Documents || len(totals) != 2*len(p.Fields) {
		return nativeFailure("candidate statistics totals differ")
	}
	for i, f := range p.Fields {
		if totals[2*i] != uint64(f.Documents) || totals[2*i+1] != f.TotalWords {
			return nativeFailure("candidate field totals differ")
		}
	}
	if err = a.changed(ctx, stats, oldStats, p.Stats, func(value any) error {
		row := value.(format.StatRow)
		_, ok, err := a.lookup(ctx, nativeCollection(format.RoleValues, p), p.Values, format.IDKey(row.DocDelta))
		if err != nil {
			return err
		}
		if !ok {
			return nativeFailure("candidate statistics ID has no values")
		}
		return nil
	}); err != nil {
		return err
	}
	if err = a.changed(ctx, nativeCollection(format.RoleValues, p), old.Values, p.Values, func(value any) error {
		row := value.(format.ValueRow)
		words, err := a.stats(ctx, p, row.DocDelta)
		if err != nil {
			return err
		}
		// IDs are global. A profile move may reuse its fragment, so probe the
		// parent's profiles rather than treating absence in one profile as new.
		for _, previous := range a.old.Profiles {
			prior, ok, err := a.lookup(ctx, nativeCollection(format.RoleValues, previous), previous.Values, format.IDKey(row.DocDelta))
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			v := prior.(format.ValueRow)
			if v.Fragment == row.Fragment && v.URL == row.URL {
				before, err := a.stats(ctx, previous, row.DocDelta)
				if err != nil {
					return err
				}
				if len(before.Fields) == 0 || len(words.Fields) == 0 || before.Fields[0].Words != words.Fields[0].Words {
					return nativeFailure("reused fragment body length differs from parent statistics")
				}
				return nil
			}
			break
		}
		raw, err := a.fetch(ctx, row.Fragment)
		if err != nil {
			return err
		}
		record, err := format.DecodeRecord(raw, row.Fragment, format.Context{})
		if err != nil {
			return err
		}
		f, ok := record.(*format.Fragment)
		if !ok || f.DocID != row.DocDelta || f.URL != row.URL {
			return nativeFailure("fragment identity differs from candidate values")
		}
		for _, w := range words.Fields {
			if w.Field == 0 && uint64(w.Words) != uint64(len(f.Spans)) {
				return nativeFailure("fragment length differs from statistics")
			}
		}
		return nil
	}); err != nil {
		return err
	}
	fieldIndices := make(map[string]int, len(p.Fields))
	for i, f := range p.Fields {
		fieldIndices[f.Name] = i
	}
	oldTerms := old.Terms
	if !slices.EqualFunc(old.Fields, p.Fields, func(a, b format.Field) bool { return a.Name == b.Name }) {
		oldTerms = emptyNative(format.RoleTerms)
	}
	terms := tree.Collection{Role: format.RoleTerms, Context: format.Context{Profile: p.Name}}
	err = a.changed(ctx, terms, oldTerms, p.Terms, func(value any) error {
		term := value.(format.Term)
		index, known := fieldIndices[term.Field]
		if !known {
			return nativeFailure("term field is not configured")
		}
		if term.DF > p.Fields[index].Documents {
			return nativeFailure("term DF exceeds field documents")
		}
		prior, ok, err := a.lookup(ctx, terms, oldTerms, term.TreeKey())
		if err != nil {
			return err
		}
		oldRoot := emptyNative(format.RolePostings)
		if ok {
			t := prior.(format.Term)
			if t.Body.Chunked {
				oldRoot = t.Body.Root
			}
		}
		if !term.Body.Chunked {
			var id uint32
			for _, row := range term.Body.Postings {
				id += row.DocDelta
				row.DocDelta = id
				if err = a.posting(ctx, p, index, row); err != nil {
					return err
				}
			}
			return nil
		}
		c := tree.Collection{Role: format.RolePostings, Context: format.Context{Profile: p.Name, Field: term.Field, Key: term.Key}}
		return a.changed(ctx, c, oldRoot, term.Body.Root, func(v any) error { return a.posting(ctx, p, index, v.(format.Posting)) })
	})
	if err != nil {
		return err
	}
	if err = a.pages(ctx, old, p); err != nil {
		return err
	}
	filters := nativeCollection(format.RoleFilters, p)
	if err = a.changed(ctx, filters, old.Filters, p.Filters, func(value any) error {
		row := value.(format.Membership)
		prior, ok, err := a.lookup(ctx, filters, old.Filters, format.TextKey(row.Field+"\x00"+row.Value))
		if err != nil {
			return err
		}
		oldRoot := emptyNative(format.RoleMembers)
		if ok {
			m := prior.(format.Membership)
			if m.Body.Chunked {
				oldRoot = m.Body.Root
			}
		}
		if !row.Body.Chunked {
			var id uint32
			for _, delta := range row.Body.Docs {
				id += delta
				if _, err = a.stats(ctx, p, id); err != nil {
					return err
				}
			}
			return nil
		}
		c := tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: p.Name, Field: row.Field, Value: row.Value}}
		return a.changed(ctx, c, oldRoot, row.Body.Root, func(v any) error { _, err := a.stats(ctx, p, v.(uint32)); return err })
	}); err != nil {
		return err
	}
	for _, sort := range p.Sorts {
		previous := emptyNative(format.RoleSorts)
		for _, s := range old.Sorts {
			if s.Field == sort.Field && s.Type == sort.Type {
				previous = s.Root
				break
			}
		}
		c := tree.Collection{Role: format.RoleSorts, SortType: sort.Type, Context: format.Context{Profile: p.Name, Field: sort.Field}}
		if err = a.changed(ctx, c, previous, sort.Root, func(v any) error { _, err := a.stats(ctx, p, v.(format.SortRow).DocDelta); return err }); err != nil {
			return err
		}
	}
	return nil
}
