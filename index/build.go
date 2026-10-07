package index

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// RankingVersion names the ranking profile a generation is built for.
const RankingVersion = "tsuri-ranking-v1"

// Default partitioning.
const (
	DefaultLeafBytes   = 128 << 10
	DefaultDocsPerLeaf = 256
	DefaultFanout      = 256
)

// Document is one searchable document.
type Document struct {
	ID         uint32
	URL        string
	Title      string
	Extraction analysis.Extraction
}

// Options control a build.
type Options struct {
	Lineage     string
	Revision    uint64
	LeafBytes   int
	DocsPerLeaf int
	Fanout      int
}

// Output is a complete generation.
type Output struct {
	Manifest *format.Manifest
	Head     []byte
	// Files maps paths relative to the index root to their bytes. It holds
	// every object, fragment and the manifest, but not the head.
	Files map[string][]byte
}

type builder struct {
	opt                  Options
	files                map[string][]byte
	priorHot             map[string]HotPostingCheckpoint
	hot                  map[string]HotPostingCheckpoint
	hotBlocksEncoded     int
	priorLexical         map[string]LexicalPostingCheckpoint
	lexical              []LexicalPostingCheckpoint
	lexicalLeavesEncoded int
}

// Build analyses docs and encodes a complete generation without document
// fields; documents with fields are rejected (package build writes them).
func Build(docs []Document, opt Options) (*Output, error) {
	if opt.Lineage == "" {
		return nil, errors.New("index: lineage is required")
	}
	if len(docs) == 0 {
		return nil, errors.New("index: no documents")
	}
	if opt.LeafBytes <= 0 {
		opt.LeafBytes = DefaultLeafBytes
	}
	if opt.DocsPerLeaf <= 0 {
		opt.DocsPerLeaf = DefaultDocsPerLeaf
	}
	if opt.Fanout < 2 {
		opt.Fanout = DefaultFanout
	}
	b := &builder{opt: opt, files: map[string][]byte{}}
	docs = append([]Document(nil), docs...)
	sort.Slice(docs, func(i, j int) bool { return docs[i].ID < docs[j].ID })
	urls := map[string]bool{}
	byProfile := map[string][]Analysed{}
	values := map[string][]format.DocValue{}
	for i, d := range docs {
		if i > 0 && docs[i-1].ID == d.ID {
			return nil, fmt.Errorf("index: duplicate document ID %d", d.ID)
		}
		if d.URL == "" || urls[d.URL] {
			return nil, fmt.Errorf("index: document %d has an empty or duplicate URL %q", d.ID, d.URL)
		}
		urls[d.URL] = true
		if d.Extraction.Fields != nil {
			return nil, fmt.Errorf("index: document %d has metadata, filters or sorts; build them with package build", d.ID)
		}
		a := analysis.AnalyseDocument(d.Extraction)
		byProfile[a.Profile] = append(byProfile[a.Profile], Analysed{ID: d.ID, Analysis: a})
		frag := &format.Fragment{DocID: d.ID, URL: d.URL, Title: d.Title, Text: d.Extraction.DisplayText}
		for _, t := range d.Extraction.Tokens {
			frag.Spans = append(frag.Spans, format.Span{Start: t.Start, End: t.End})
		}
		for _, an := range d.Extraction.Anchors {
			frag.Anchors = append(frag.Anchors, format.FragmentAnchor{ID: an.ID, Element: an.Element, Text: an.Text, Start: an.StartPosition, End: an.EndPosition})
		}
		fd, err := b.put(frag)
		if err != nil {
			return nil, fmt.Errorf("index: fragment of document %d: %w", d.ID, err)
		}
		values[a.Profile] = append(values[a.Profile], format.DocValue{
			DocID: d.ID, Language: a.Profile, URL: d.URL, WordCount: a.WordCount,
			Fragment: fd.Digest, FragStored: fd.StoredSize, FragSize: fd.DecodedSize,
		})
	}

	m := &format.Manifest{
		Schema: format.QueryManifestSchema, Format: format.Version{Major: format.Major, Minor: format.Minor},
		Analyser: analysis.AnalyserVersion, Ranking: RankingVersion, Lineage: opt.Lineage, Revision: opt.Revision,
	}
	profiles := make([]string, 0, len(byProfile))
	for p := range byProfile {
		profiles = append(profiles, p)
	}
	sort.Strings(profiles)
	for _, p := range profiles {
		q, refs, err := b.columns(p, values[p])
		if err != nil {
			return nil, fmt.Errorf("index: profile %s columns: %w", p, err)
		}
		var root format.Descriptor
		if hasTerms(byProfile[p]) {
			root, err = b.postings(byProfile[p])
			if err != nil {
				return nil, fmt.Errorf("index: profile %s: %w", p, err)
			}
		}
		var words uint64
		for _, a := range byProfile[p] {
			words += uint64(a.Analysis.WordCount)
		}
		stats, err := b.queryStats(p, values[p])
		if err != nil {
			return nil, err
		}
		m.Languages = append(m.Languages, format.LanguageRoot{QueryStats: &stats, Profile: p, Documents: uint32(len(byProfile[p])), TotalWords: words, Postings: root, QueryValues: &q, FragmentRefs: &refs})
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	mb, err := format.EncodeJSON(m)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(mb)
	digest := hex.EncodeToString(sum[:])
	b.files[format.ManifestPath(digest)] = mb
	head, err := format.EncodeJSON(format.Head{
		Schema: format.HeadSchema, FormatMajor: format.Major,
		Manifest: format.FileRef{Path: format.ManifestPath(digest), Digest: digest, Size: uint32(len(mb))},
	})
	if err != nil {
		return nil, err
	}
	return &Output{Manifest: m, Head: head, Files: b.files}, nil
}

func (b *builder) put(r format.Record) (format.Descriptor, error) {
	stored, d, err := format.Encode(r)
	if err != nil {
		return d, err
	}
	b.files[d.Path()] = stored
	return d, nil
}

func (b *builder) entry(low, high string, r format.Record) (format.DirEntry, error) {
	d, err := b.put(r)
	if err != nil {
		return format.DirEntry{}, err
	}
	return format.DirEntry{Low: low, High: high, Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}, nil
}

// directory groups entries into directory levels until one root remains.
func (b *builder) directory(entries []format.DirEntry) (format.Descriptor, error) {
	for {
		var parents []format.DirEntry
		for i := 0; i < len(entries); i += b.opt.Fanout {
			group := entries[i:min(i+b.opt.Fanout, len(entries))]
			if len(entries) <= b.opt.Fanout {
				return b.put(&format.Directory{Entries: group})
			}
			e, err := b.entry(group[0].Low, group[len(group)-1].High, &format.Directory{Entries: group})
			if err != nil {
				return format.Descriptor{}, err
			}
			parents = append(parents, e)
		}
		entries = parents
	}
}

// DocKey writes a document ID as a directory range key.
func DocKey(id uint32) string {
	var key [10]byte
	for i := len(key) - 1; i >= 0; i-- {
		key[i] = byte('0' + id%10)
		id /= 10
	}
	return string(key[:])
}

func (b *builder) postings(docs []Analysed) (format.Descriptor, error) {
	terms, err := Postings(docs)
	if err != nil {
		return format.Descriptor{}, err
	}
	a := docs[0].Analysis
	return b.postingTerms(a.Version, a.Profile, terms)
}

func (b *builder) postingTerms(analyser, profile string, terms []format.TermPostings) (format.Descriptor, error) {
	var entries []format.DirEntry
	flush := func(leaf []format.TermPostings) error {
		record := &format.PostingsLeaf{Analyser: analyser, Profile: profile, Terms: leaf}
		low, high := leaf[0].Key, leaf[len(leaf)-1].Key
		if old, ok := b.priorLexical[low]; ok && old.Entry.High == high {
			decoded, err := format.DecodeRecord(old.Entry.Descriptor(), old.Stored)
			if err != nil {
				return err
			}
			if reflect.DeepEqual(decoded, record) {
				entries = append(entries, old.Entry)
				b.lexical = append(b.lexical, LexicalPostingCheckpoint{Entry: old.Entry, Stored: append([]byte(nil), old.Stored...)})
				return nil
			}
		}
		e, err := b.entry(low, high, record)
		if err != nil {
			return err
		}
		b.lexicalLeavesEncoded++
		b.lexical = append(b.lexical, LexicalPostingCheckpoint{Entry: e, Stored: append([]byte(nil), b.files[e.Descriptor().Path()]...)})
		entries = append(entries, e)
		return nil
	}
	var leaf []format.TermPostings
	size := 0
	for _, t := range terms {
		hot, err := HotPostings(analyser, profile, t, b.opt.LeafBytes)
		if err != nil {
			return format.Descriptor{}, err
		}
		if hot {
			if len(leaf) > 0 {
				if err := flush(leaf); err != nil {
					return format.Descriptor{}, err
				}
				leaf, size = nil, 0
			}
			var prior *HotPostingCheckpoint
			if old, ok := b.priorHot[t.Key]; ok {
				prior = &old
			}
			checkpoint, err := AssemblePostingsIncremental(analyser, profile, t, b.opt, prior)
			tree := checkpoint.Tree
			if err != nil {
				return format.Descriptor{}, err
			}
			if b.hot != nil {
				b.hot[t.Key] = checkpoint
			}
			b.hotBlocksEncoded += checkpoint.BlocksEncoded
			for path, data := range tree.Files {
				b.files[path] = data
			}
			d := tree.Root
			entries = append(entries, format.DirEntry{Low: t.Key, High: t.Key, Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize})
			continue
		}
		n, err := format.PayloadSize(t)
		if err != nil {
			return format.Descriptor{}, err
		}
		if len(leaf) > 0 && size+n > b.opt.LeafBytes {
			if err := flush(leaf); err != nil {
				return format.Descriptor{}, err
			}
			leaf, size = nil, 0
		}
		leaf = append(leaf, t)
		size += n
	}
	if len(leaf) > 0 {
		if err := flush(leaf); err != nil {
			return format.Descriptor{}, err
		}
	}
	return b.directory(entries)
}

// Write writes the generation under root: files that differ first, then
// head.json through a uniquely named temporary file and rename, skipping
// the head when its bytes are unchanged. It is a local single-writer
// exporter with no parent precondition, not a publisher.
func (o *Output) Write(root string) error {
	paths := make([]string, 0, len(o.Files))
	for p := range o.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if old, err := os.ReadFile(full); err == nil && string(old) == string(o.Files[p]) {
			continue
		}
		if err := os.WriteFile(full, o.Files[p], 0o644); err != nil {
			return err
		}
	}
	head := filepath.Join(root, "head.json")
	if old, err := os.ReadFile(head); err == nil && string(old) == string(o.Head) {
		return nil
	}
	f, err := os.CreateTemp(root, ".head-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(o.Head); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, head)
}

func hasTerms(docs []Analysed) bool {
	for _, d := range docs {
		if len(d.Analysis.Terms) > 0 {
			return true
		}
	}
	return false
}
