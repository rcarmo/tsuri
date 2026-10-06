package index_test

import (
	"encoding/json"
	"fmt"
	"sort"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

type layoutKindCost struct {
	Kind           format.Kind `json:"kind"`
	Objects        uint64      `json:"objects"`
	Stored         uint64      `json:"stored_bytes"`
	Raw            uint64      `json:"decoded_envelope_bytes"`
	MaxStored      uint32      `json:"maxStored"`
	MaxRaw         uint32      `json:"maxRaw"`
	Rows           uint64      `json:"rows"`
	Terms          uint64      `json:"terms"`
	DocTerms       uint64      `json:"doc_terms"`
	Runs           uint64      `json:"runs"`
	Positions      uint64      `json:"positions"`
	Surfaces       uint64      `json:"surfaces"`
	Anchors        uint64      `json:"anchors"`
	HotTerms       uint64      `json:"term_payloads_over_target"`
	MaxTermPayload int         `json:"max_term_payload_bytes"`
}

type layoutProfile struct {
	Fixture           string            `json:"fixture"`
	Scope             string            `json:"scope"`
	Documents         int               `json:"documents"`
	LeafPayloadTarget int               `json:"leaf_payload_target_bytes"`
	Kinds             []*layoutKindCost `json:"kinds"`
	Roles             map[string]int    `json:"role_objects_nonadditive"`
	UniqueStored      uint64            `json:"unique_object_stored_bytes"`
	UniqueRaw         uint64            `json:"unique_object_decoded_envelope_bytes"`
	OutputFiles       uint64            `json:"output_files_bytes"`
	ManifestJSON      uint64            `json:"manifest_json_bytes"`
	HeadJSON          uint64            `json:"head_json_bytes"`
	Client            uint64            `json:"client_bytes"`
}

type layoutCensus struct {
	profile   layoutProfile
	seen      map[string]format.Descriptor
	roles     map[string]map[string]bool
	fragments map[uint32]*format.Fragment
	refs      map[uint32]format.Descriptor
}

func newLayoutCensus(name, scope string, n, target int) *layoutCensus {
	c := &layoutCensus{
		profile: layoutProfile{Fixture: name, Scope: scope, Documents: n, LeafPayloadTarget: target, Roles: map[string]int{}},
		seen:    map[string]format.Descriptor{}, roles: map[string]map[string]bool{},
		fragments: map[uint32]*format.Fragment{}, refs: map[uint32]format.Descriptor{},
	}
	for k := format.KindPostings; k <= format.KindQueryStats; k++ {
		c.profile.Kinds = append(c.profile.Kinds, &layoutKindCost{Kind: k})
	}
	return c
}

// Decode verifies gzip length, inflated envelope length, digest and typed data.
// Role membership may overlap; only the digest census contributes byte totals.
func (c *layoutCensus) walk(t *testing.T, files map[string][]byte, d format.Descriptor, role string) {
	t.Helper()
	if c.roles[role] == nil {
		c.roles[role] = map[string]bool{}
	}
	if c.roles[role][d.Digest] {
		return
	}
	c.roles[role][d.Digest] = true
	if old, ok := c.seen[d.Digest]; ok && old != d {
		t.Fatalf("conflicting descriptor: %+v / %+v", old, d)
	}
	stored, ok := files[d.Path()]
	if !ok {
		t.Fatalf("missing object %s", d.Path())
	}
	if d.StoredSize == 0 || d.StoredSize > format.MaxStoredSize || d.DecodedSize == 0 || d.DecodedSize > format.MaxDecodedSize {
		t.Fatalf("object limits: %+v", d)
	}
	r := format.NewRecord(d.Kind)
	if r == nil {
		t.Fatalf("unknown kind %d", d.Kind)
	}
	if err := format.Decode(d, stored, r); err != nil {
		t.Fatalf("%s: %v", d.Path(), err)
	}
	_, counted := c.seen[d.Digest]
	if !counted {
		c.seen[d.Digest] = d
		m := c.profile.Kinds[int(d.Kind)-1]
		m.Objects++
		m.Stored += uint64(len(stored))
		m.Raw += uint64(d.DecodedSize)
		m.MaxStored = max(m.MaxStored, d.StoredSize)
		m.MaxRaw = max(m.MaxRaw, d.DecodedSize)
		c.profile.UniqueStored += uint64(len(stored))
		c.profile.UniqueRaw += uint64(d.DecodedSize)
		switch v := r.(type) {
		case *format.PostingsLeaf:
			m.Terms += uint64(len(v.Terms))
			for _, term := range v.Terms {
				n, err := format.PayloadSize(term)
				if err != nil {
					t.Fatal(err)
				}
				m.MaxTermPayload = max(m.MaxTermPayload, n)
				if n > c.profile.LeafPayloadTarget {
					m.HotTerms++
				}
				m.Surfaces += uint64(len(term.Surfaces))
				m.DocTerms += uint64(len(term.Docs))
				for _, doc := range term.Docs {
					m.Runs += uint64(len(doc.Runs))
					for _, run := range doc.Runs {
						m.Positions += uint64(len(run.Positions))
					}
				}
			}
		case *format.PostingsRoot:
			m.Terms++
			m.DocTerms += uint64(v.DF)
		case *format.Directory:
			m.Rows += uint64(len(v.Entries))
		case *format.DocValues:
			m.Rows += uint64(len(v.Docs))
		case *format.FilterLeaf:
			for _, membership := range v.Memberships {
				m.Rows += uint64(len(membership.Docs))
			}
		case *format.QueryStats:
			m.Rows += uint64(len(v.Docs))
		case *format.QueryValues:
			m.Rows += uint64(len(v.Docs))
		case *format.FragmentRefs:
			m.Rows += uint64(len(v.Docs))
		case *format.SortValues:
			m.Rows += uint64(len(v.Docs))
		case *format.Fragment:
			m.Rows++
			m.Positions += uint64(len(v.Spans))
			m.Anchors += uint64(len(v.Anchors))
			if _, exists := c.fragments[v.DocID]; exists {
				t.Fatalf("duplicate fragment document %d", v.DocID)
			}
			c.fragments[v.DocID], c.refs[v.DocID] = v, d
		}
	}
	switch v := r.(type) {
	case *format.PostingsRoot:
		c.walk(t, files, v.Blocks.Descriptor(), "hot-blocks")
	case *format.Directory:
		for _, e := range v.Entries {
			c.walk(t, files, e.Descriptor(), role)
		}
	case *format.FragmentRefs:
		for i := range v.Docs {
			c.walk(t, files, format.Descriptor{Kind: format.KindFragment, Digest: v.Digests[i], StoredSize: v.StoredSizes[i], DecodedSize: v.DecodedSizes[i]}, "fragments")
		}
	case *format.DocValues:
		for _, doc := range v.Docs {
			c.walk(t, files, format.Descriptor{Kind: format.KindFragment, Digest: doc.Fragment, StoredSize: doc.FragStored, DecodedSize: doc.FragSize}, "fragments")
		}
	}
}

func (c *layoutCensus) log(t *testing.T) {
	t.Helper()
	for role, objects := range c.roles {
		c.profile.Roles[role] = len(objects)
	}
	b, err := json.Marshal(c.profile)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(b))
}

func TestBinaryLayoutProfile(t *testing.T) {
	for _, n := range []int{1, 128} {
		t.Run(fmt.Sprintf("docs_%d", n), func(t *testing.T) {
			const target = 64
			var docs []index.Document
			for i := 0; i < n; i++ {
				id := uint32(7 + 17*i)
				lang, word := "en", "salmon"
				if i%2 != 0 {
					lang, word = "pt", "peixe"
				}
				text := word + " " + word
				ex := analysis.Extraction{
					SourceKey: fmt.Sprintf("synthetic-%d", i), Profile: analysis.ExtractionProfile, Language: lang, DisplayText: text,
					Tokens: []analysis.Token{
						{Text: word, Start: 0, End: uint32(len(word)), Position: 0, Weight: 48, Origin: "heading"},
						{Text: word, Start: uint32(len(word) + 1), End: uint32(len(text)), Position: 1, Weight: 24, Origin: "body"},
					},
					Anchors: []analysis.Anchor{{ID: "heading", Element: "h1", Text: word, StartPosition: 0, EndPosition: 1}},
				}
				docs = append(docs, index.Document{ID: id, URL: fmt.Sprintf("/synthetic/%04d", i), Title: word, Extraction: ex})
			}
			out, err := index.Build(docs, index.Options{Lineage: "public-layout-fixture", Revision: 1, LeafBytes: target, DocsPerLeaf: 64, Fanout: 4})
			if err != nil {
				t.Fatal(err)
			}
			if out.Manifest.Schema != format.QueryManifestSchema {
				t.Fatalf("schema %s", out.Manifest.Schema)
			}
			c := newLayoutCensus(fmt.Sprintf("docs_%d", n), "index.Build-v4-generation", n, target)
			for _, l := range out.Manifest.Languages {
				c.walk(t, out.Files, l.Postings, "postings/"+l.Profile)
				c.walk(t, out.Files, *l.QueryStats, "query_stats/"+l.Profile)
				c.walk(t, out.Files, *l.QueryValues, "query_values/"+l.Profile)
				c.walk(t, out.Files, *l.FragmentRefs, "fragment_refs/"+l.Profile)
			}
			head, err := format.DecodeHead(out.Head)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := format.DecodeManifest(head.Manifest, out.Files[head.Manifest.Path]); err != nil {
				t.Fatal(err)
			}
			c.profile.HeadJSON = uint64(len(out.Head))
			for path, data := range out.Files {
				c.profile.OutputFiles += uint64(len(data))
				if path == head.Manifest.Path {
					c.profile.ManifestJSON += uint64(len(data))
					continue
				}
				found := false
				for _, d := range c.seen {
					if d.Path() == path {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("unreachable output %s", path)
				}
			}
			if c.profile.UniqueStored+c.profile.ManifestJSON != c.profile.OutputFiles {
				t.Fatal("output byte reconciliation")
			}
			if len(c.fragments) != n {
				t.Fatalf("unique documents %d, want %d", len(c.fragments), n)
			}
			p := c.profile.Kinds[int(format.KindPostings)-1]
			profiles := uint64(1)
			if n > 1 {
				profiles = 2
			}
			wrappers := c.profile.Kinds[int(format.KindPostingsRoot)-1]
			// Target64 splits this two-run fixture into singleton hot blocks
			// at n128. Local surface dictionaries repeat across blocks.
			physicalTerms := profiles
			if n == 128 {
				physicalTerms = uint64(n)
				if wrappers.Terms != profiles || wrappers.DocTerms != uint64(n) {
					t.Fatalf("logical wrapper counts %+v", wrappers)
				}
			} else if wrappers.Objects != 0 {
				t.Fatalf("unexpected singleton hot wrapper %+v", wrappers)
			}
			if p.Terms != physicalTerms || p.Surfaces != physicalTerms || p.DocTerms != uint64(n) || p.Runs != uint64(2*n) || p.Positions != uint64(2*n) {
				t.Fatalf("hand-counted physical postings mismatch: %+v", p)
			}
			for _, k := range []format.Kind{format.KindQueryStats, format.KindQueryValues, format.KindFragmentRefs, format.KindFragment} {
				if c.profile.Kinds[int(k)-1].Rows != uint64(n) {
					t.Fatalf("kind %d rows", k)
				}
			}
			f := c.profile.Kinds[int(format.KindFragment)-1]
			if f.Anchors != uint64(n) || f.Positions != uint64(2*n) {
				t.Fatalf("fragment counts: %+v", f)
			}
			for _, k := range []format.Kind{format.KindDocValues, format.KindFilters, format.KindSortValues} {
				if c.profile.Kinds[int(k)-1].Objects != 0 {
					t.Fatalf("unexpected native kind %d", k)
				}
			}
			// Target exceedance is an observation; Decode still enforces hard limits.
			c.log(t)

			// These three kinds are codec fixtures, not output from index.Build.
			s := newLayoutCensus(c.profile.Fixture, "supplemental-codec-records-with-fragment-dependencies", n, target)
			files := map[string][]byte{}
			legacy := &format.DocValues{}
			filters := &format.FilterLeaf{Memberships: []format.FilterMembership{{Field: "tag", Value: "public"}}}
			sorts := &format.SortValues{Profile: "en", Field: "rank", Type: format.SortTypeNumber}
			var prev uint32
			for _, doc := range docs {
				fd := c.refs[doc.ID]
				files[fd.Path()] = out.Files[fd.Path()]
				legacy.Docs = append(legacy.Docs, format.DocValue{DocID: doc.ID, Language: doc.Extraction.Language, URL: doc.URL, WordCount: 2, Fragment: fd.Digest, FragStored: fd.StoredSize, FragSize: fd.DecodedSize})
				filters.Memberships[0].Docs = append(filters.Memberships[0].Docs, doc.ID-prev)
				// This standalone column uses only EN rows, preserving profile membership.
				if doc.Extraction.Language == "en" {
					last := uint32(0)
					if len(sorts.Docs) > 0 {
						for _, delta := range sorts.Docs {
							last += delta
						}
					}
					sorts.Docs = append(sorts.Docs, doc.ID-last)
					sorts.Values = append(sorts.Values, "1")
				}
				prev = doc.ID
			}
			for _, record := range []format.Record{legacy, filters, sorts} {
				stored, d, err := format.Encode(record)
				if err != nil {
					t.Fatal(err)
				}
				files[d.Path()] = stored
				s.walk(t, files, d, fmt.Sprintf("codec-kind-%d", d.Kind))
			}
			for _, k := range []format.Kind{format.KindDocValues, format.KindFilters} {
				if s.profile.Kinds[int(k)-1].Rows != uint64(n) {
					t.Fatalf("supplement kind %d rows", k)
				}
			}
			if s.profile.Kinds[int(format.KindSortValues)-1].Rows != uint64((n+1)/2) {
				t.Fatal("supplement sort rows")
			}
			paths := make([]string, 0, len(files))
			for path := range files {
				paths = append(paths, path)
			}
			sort.Strings(paths)
			for _, path := range paths {
				s.profile.OutputFiles += uint64(len(files[path]))
			}
			if s.profile.UniqueStored != s.profile.OutputFiles {
				t.Fatal("supplement byte reconciliation")
			}
			s.log(t)
		})
	}
}
