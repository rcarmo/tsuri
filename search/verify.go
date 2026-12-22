package search

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

type auditFetcher struct {
	source Fetcher
	paths  map[string]bool
}

func (f *auditFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, wrap(path, err)
	}
	raw, err := f.source.Fetch(ctx, path, limit)
	if err != nil {
		return nil, wrap(path, err)
	}
	if int64(len(raw)) > limit {
		return nil, failure(path, format.CodeSize, "audit response exceeds limit")
	}
	if err = ctx.Err(); err != nil {
		return nil, wrap(path, err)
	}
	f.paths[path] = true
	return raw, nil
}

type generationAudit struct {
	e         *Engine
	fetch     *auditFetcher
	seen      map[format.Digest]format.Descriptor
	ids       map[uint32]bool
	urls      map[string]bool
	sortTypes map[string]uint8
}

func (a *generationAudit) inconsistent(path, message string) error {
	return failure(path, CodeInconsistent, message)
}
func (a *generationAudit) raw(ctx context.Context, d format.Descriptor) ([]byte, error) {
	if old, ok := a.seen[d.Digest]; ok && old != d {
		return nil, failure(d.Path(), format.CodeDescriptor, "conflicting audit descriptor")
	}
	a.seen[d.Digest] = d
	return a.fetch.Fetch(ctx, d.Path(), int64(d.StoredSize))
}
func (a *generationAudit) collection(ctx context.Context, defaultPath string, c tree.Collection, root format.Root, visit func(any) error) error {
	path := defaultPath
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) { path = d.Path(); return a.raw(ctx, d) }
	err := tree.VerifyCanonical(ctx, fetch, c, root, func(item tree.Item) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		value, err := c.Value(item)
		if err != nil {
			return err
		}
		return visit(value)
	})
	if err != nil {
		var existing *Error
		if errors.As(err, &existing) {
			return existing
		}
		return wrap(path, err)
	}
	return nil
}
func (a *generationAudit) asset(ctx context.Context, asset format.Asset) error {
	raw, err := a.fetch.Fetch(ctx, asset.Path, int64(asset.Size))
	if err != nil {
		return err
	}
	if uint64(len(raw)) != uint64(asset.Size) || fmt.Sprintf("%x", sha256.Sum256(raw)) != string(asset.Digest) {
		return failure(asset.Path, format.CodeDigest, "asset size or digest differs")
	}
	return nil
}

func auditInlinePostingSize(key string, surfs []string, docDelta uint32, runs []format.DocRun) int {
	n := 1 + auditCBORWidth(docDelta) + auditCBORWidth(uint32(len(runs)))
	for _, r := range runs {
		var sidx uint32
		if r.Surface != key {
			pos, _ := slices.BinarySearch(surfs, r.Surface)
			sidx = uint32(pos + 1)
		}
		n += 1 + auditCBORWidth(uint32(r.Weight)) + auditCBORWidth(uint32(r.Flags)) + auditCBORWidth(sidx) + auditCBORWidth(uint32(len(r.Positions)))
		for _, p := range r.Positions {
			n += auditCBORWidth(p)
		}
	}
	return n
}

func (a *generationAudit) profile(ctx context.Context, pref format.ProfileRef) error {
	piPath := pref.Index.Path()
	piRaw, err := a.raw(ctx, pref.Index)
	if err != nil {
		return err
	}
	rec, err := format.DecodeRecord(piRaw, pref.Index, format.Context{Analyser: a.e.manifest.Analyser, Profile: pref.Name})
	if err != nil {
		return wrap(piPath, err)
	}
	p, ok := rec.(*format.ProfileIndex)
	if !ok {
		return failure(piPath, format.CodeKind, "expected profile index")
	}
	if p.Ranking != a.e.manifest.Ranking || p.Documents != pref.Documents {
		return a.inconsistent(piPath, "profile index header differs from manifest")
	}

	pages := p.ExpandPages()
	if uint64(len(pages)) != uint64(p.Documents) {
		return a.inconsistent(piPath, "page count differs from profile documents")
	}
	metaDocs := map[string]uint32{}
	urlsByRank := make([]string, len(pages))
	pageIdx := 0
	err = a.collection(ctx, piPath, tree.Collection{Role: format.RolePages, Context: format.Context{Profile: p.Name}}, p.Pages, func(value any) error {
		prow := value.(format.PageRow)
		if pageIdx >= len(pages) || pages[pageIdx].DocDelta != prow.DocDelta {
			return a.inconsistent(piPath, "page leaf document IDs differ from profile columns")
		}
		page := pages[pageIdx]
		pageIdx++
		if a.ids[page.DocDelta] {
			return a.inconsistent(piPath, "document ID belongs to multiple profiles")
		}
		a.ids[page.DocDelta] = true
		fDesc := prow.Fragment()
		fRaw, err := a.raw(ctx, fDesc)
		if err != nil {
			return err
		}
		fRec, err := format.DecodeRecord(fRaw, fDesc, format.Context{})
		if err != nil {
			return wrap(fDesc.Path(), err)
		}
		f, ok := fRec.(*format.Fragment)
		if !ok || f.DocID != page.DocDelta {
			return failure(fDesc.Path(), CodeInconsistent, "fragment identity differs from profile pages")
		}
		if a.urls[f.URL] {
			return a.inconsistent(fDesc.Path(), "duplicate live document URL")
		}
		a.urls[f.URL] = true
		urlsByRank[page.URLRank] = f.URL
		if uint64(page.Words[0]) != uint64(len(f.Spans)) {
			return failure(fDesc.Path(), CodeInconsistent, "fragment body length differs from profile pages")
		}
		for _, m := range f.Meta {
			metaDocs[m.Key]++
		}
		return nil
	})
	if err != nil {
		return err
	}
	if pageIdx != len(pages) {
		return a.inconsistent(piPath, "page leaf count differs from profile documents")
	}
	for fi := 2; fi < len(p.Fields); fi++ {
		key := strings.TrimPrefix(p.Fields[fi].Name, "meta:")
		if p.Fields[fi].Documents != metaDocs[key] {
			return a.inconsistent(piPath, "metadata field document count differs from fragments")
		}
	}
	for i := 1; i < len(urlsByRank); i++ {
		if urlsByRank[i-1] >= urlsByRank[i] {
			return a.inconsistent(piPath, "page URLRank order differs from canonical URLs")
		}
	}

	err = a.collection(ctx, piPath, tree.Collection{Role: format.RoleTerms, Context: format.Context{Profile: p.Name}}, p.Terms, func(value any) error {
		term := value.(format.Term)
		if int(term.Field) >= len(p.Fields) {
			return a.inconsistent(piPath, "term field index is not configured")
		}
		count := uint64(0)
		var inlineDocs []format.DocPosting
		var inlineSurfs []string
		inlineSize := 2 + auditCBORWidth(term.DF)
		var previous uint32
		check := func(row format.DocPosting) error {
			count++
			if count > uint64(term.DF) {
				return a.inconsistent(piPath, "posting count exceeds DF")
			}
			page, exists := format.PageInExpanded(pages, row.DocID)
			if !exists || page.Words[term.Field] == 0 {
				return a.inconsistent(piPath, "posting ID missing or empty in profile pages")
			}
			maxWords := page.Words[term.Field]
			for _, run := range row.Runs {
				var pos uint64
				for _, d := range run.Positions {
					pos += uint64(d)
					if pos >= uint64(maxWords) {
						return a.inconsistent(piPath, "posting position exceeds page field length")
					}
				}
			}
			if inlineSize <= tree.InlineLimit {
				surfChanged := false
				for _, r := range row.Runs {
					if r.Surface != term.Key {
						idx, found := slices.BinarySearch(inlineSurfs, r.Surface)
						if !found {
							inlineSurfs = slices.Insert(inlineSurfs, idx, r.Surface)
							surfChanged = true
						}
					}
				}
				inlineDocs = append(inlineDocs, row)
				if surfChanged {
					inlineSize = 2 + auditCBORWidth(term.DF)
					var prev uint32
					for i, dp := range inlineDocs {
						d := dp.DocID
						if i > 0 {
							d = dp.DocID - prev
						}
						prev = dp.DocID
						inlineSize += auditInlinePostingSize(term.Key, inlineSurfs, d, dp.Runs)
					}
				} else {
					delta := row.DocID
					if count > 1 {
						delta -= previous
					}
					inlineSize += auditInlinePostingSize(term.Key, inlineSurfs, delta, row.Runs)
				}
			}
			previous = row.DocID
			return nil
		}
		if term.Body.Chunked {
			fieldStr := strconv.FormatUint(uint64(term.Field), 10)
			sumIdx := 0
			var prevSumDoc uint32
			err := a.collection(ctx, piPath, tree.Collection{Role: format.RolePostings, Context: format.Context{Profile: p.Name, Field: fieldStr, Key: term.Key}}, term.Body.Root, func(v any) error {
				dp := v.(format.DocPosting)
				wantDelta := dp.DocID
				if sumIdx > 0 {
					wantDelta -= prevSumDoc
				}
				prevSumDoc = dp.DocID
				pr, vr := format.DocPostingWeights(dp)
				if sumIdx >= len(term.Body.SummaryDocs) || term.Body.SummaryDocs[sumIdx] != wantDelta || term.Body.SummaryPrimary[sumIdx] != pr || term.Body.SummaryVariant[sumIdx] != vr {
					return a.inconsistent(piPath, "chunked summary disagrees with posting chunk")
				}
				sumIdx++
				return check(dp)
			})
			if err != nil {
				return err
			}
			if inlineSize <= tree.InlineLimit {
				return a.inconsistent(piPath, "chunked postings fit inline")
			}
		} else {
			docs, err := format.UnpackPostings(term.Key, term.Surfaces, term.Body.Postings)
			if err != nil {
				return wrap(piPath, err)
			}
			for _, row := range docs {
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := check(row); err != nil {
					return err
				}
			}
			if inlineSize > tree.InlineLimit {
				return a.inconsistent(piPath, "inline postings exceed limit")
			}
		}
		if count != uint64(term.DF) {
			return a.inconsistent(piPath, "posting count differs from DF")
		}
		return nil
	})
	if err != nil {
		return err
	}

	err = a.collection(ctx, piPath, tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: p.Name}}, p.Filters, func(value any) error {
		membership := value.(format.Membership)
		count := uint64(0)
		size := 2 + auditCBORWidth(membership.Count)
		var previous uint32
		check := func(id uint32) error {
			count++
			if count > uint64(membership.Count) {
				return a.inconsistent(piPath, "member count exceeds declaration")
			}
			if _, ok := format.PageInExpanded(pages, id); !ok {
				return a.inconsistent(piPath, "filter member missing from profile pages")
			}
			if size <= tree.RootLimit {
				size += auditCBORWidth(id - previous)
			}
			previous = id
			return nil
		}
		if membership.Body.Chunked {
			err := a.collection(ctx, piPath, tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: p.Name, Field: membership.Field, Value: membership.Value}}, membership.Body.Root, func(v any) error { return check(v.(uint32)) })
			if err != nil {
				return err
			}
			if size <= tree.RootLimit {
				return a.inconsistent(piPath, "chunked members fit inline")
			}
		} else {
			var id uint32
			for _, delta := range membership.Body.Docs {
				if err := ctx.Err(); err != nil {
					return err
				}
				id += delta
				if err := check(id); err != nil {
					return err
				}
			}
			if size > tree.RootLimit {
				return a.inconsistent(piPath, "inline members exceed limit")
			}
		}
		if count != uint64(membership.Count) {
			return a.inconsistent(piPath, "member count differs from declaration")
		}
		return nil
	})
	if err != nil {
		return err
	}

	for _, root := range p.Sorts {
		if kind, ok := a.sortTypes[root.Field]; ok && kind != root.Type {
			return a.inconsistent(piPath, "sort type differs across profiles")
		}
		a.sortTypes[root.Field] = root.Type
		err = a.collection(ctx, piPath, tree.Collection{Role: format.RoleSorts, SortType: root.Type, Context: format.Context{Profile: p.Name, Field: root.Field}}, root.Root, func(v any) error {
			if _, ok := format.PageInExpanded(pages, v.(format.SortRow).DocDelta); !ok {
				return a.inconsistent(piPath, "sort row missing from profile pages")
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
func auditCBORWidth(n uint32) int {
	switch {
	case n < 24:
		return 1
	case n <= 255:
		return 2
	case n <= 65535:
		return 3
	default:
		return 5
	}
}
func verifyGeneration(ctx context.Context, f Fetcher, ref *format.FileRef) ([]string, error) {
	if f == nil {
		return nil, failure("head.json", format.CodeInvalid, "missing audit fetcher")
	}
	tracking := &auditFetcher{source: f, paths: map[string]bool{}}
	var e *Engine
	var err error
	if ref == nil {
		e, err = Open(ctx, tracking)
	} else {
		e, err = OpenManifest(ctx, tracking, *ref)
	}
	if err != nil {
		return nil, err
	}
	a := &generationAudit{e: e, fetch: tracking, seen: map[format.Digest]format.Descriptor{}, ids: map[uint32]bool{}, urls: map[string]bool{}, sortTypes: map[string]uint8{}}
	for _, asset := range e.manifest.Assets {
		if err = a.asset(ctx, asset); err != nil {
			return nil, err
		}
	}
	for _, p := range e.manifest.Profiles {
		if err = a.profile(ctx, p); err != nil {
			return nil, err
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, wrap(e.head.Manifest.Path, err)
	}
	paths := make([]string, 0, len(tracking.paths))
	for p := range tracking.paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}

func Verify(ctx context.Context, f Fetcher) ([]string, error) {
	return verifyGeneration(ctx, f, nil)
}
func VerifyManifest(ctx context.Context, f Fetcher, ref format.FileRef) ([]string, error) {
	return verifyGeneration(ctx, f, &ref)
}
