package index

import (
	"fmt"

	"gitea.local/rcarmo/tsuri/format"
)

// BuildFieldTrees assembles one profile's postings and URL-free field lengths.
func BuildFieldTrees(docs []FieldDocument, opt Options) ([]format.FieldRoot, map[string][]byte, error) {
	if opt.LeafBytes < 1 || opt.LeafBytes > format.MaxDecodedSize || opt.DocsPerLeaf < 1 || opt.DocsPerLeaf > 1<<16 || opt.Fanout < 2 || opt.Fanout > 4096 {
		return nil, nil, fmt.Errorf("index: invalid field partition options")
	}
	fields, err := PostingsByField(docs)
	if err != nil {
		return nil, nil, err
	}
	if len(fields) == 0 {
		return nil, nil, fmt.Errorf("index: no searchable fields")
	}
	roots := make([]format.FieldRoot, 0, len(fields))
	files := map[string][]byte{}
	for _, f := range fields {
		root, objects, err := BuildFieldTree(f, opt)
		if err != nil {
			return nil, nil, err
		}
		roots = append(roots, root)
		for path, data := range objects {
			files[path] = data
		}
	}
	return roots, files, nil
}

// BuildFieldTree emits one field's complete object closure.
func BuildFieldTree(f FieldPostings, opt Options) (format.FieldRoot, map[string][]byte, error) {
	if opt.LeafBytes < 1 || opt.LeafBytes > format.MaxDecodedSize || opt.DocsPerLeaf < 1 || opt.DocsPerLeaf > 1<<16 || opt.Fanout < 2 || opt.Fanout > 4096 {
		return format.FieldRoot{}, nil, fmt.Errorf("index: invalid field partition options")
	}
	out, err := BuildFieldTreeCheckpoint(f, opt, nil, nil)
	return out.Root, out.Files, err
}

// FieldTreeCheckpoint records numeric statistics leaves and newly encoded files.
// Incremental Files excludes reused leaves; callers retain their sized closure.
type LexicalPostingCheckpoint struct {
	Entry  format.DirEntry
	Stored []byte
}

type FieldTreeCheckpoint struct {
	Root                 format.FieldRoot
	Files                map[string][]byte
	StatsBuckets         map[uint32]format.DirEntry
	StatsBucketsEncoded  int
	Hot                  map[string]HotPostingCheckpoint
	PostingBlocksEncoded int
	Lexical              []LexicalPostingCheckpoint
	LexicalLeavesEncoded int
}

// BuildFieldTreeCheckpoint reuses unchanged statistics buckets. Previous entries
// must be independently validated and use identical profile and partition options.
// Hot blocks and ordinary lexical ranges reuse validated canonical checkpoints.
// Packing and partition derivation still scan the field's terms.
func BuildFieldTreeCheckpoint(f FieldPostings, opt Options, previous *FieldTreeCheckpoint, oldLengths []FieldLength) (FieldTreeCheckpoint, error) {
	if opt.LeafBytes < 1 || opt.LeafBytes > format.MaxDecodedSize || opt.DocsPerLeaf < 1 || opt.DocsPerLeaf > 1<<16 || opt.Fanout < 2 || opt.Fanout > 4096 {
		return FieldTreeCheckpoint{}, fmt.Errorf("index: invalid field partition options")
	}
	b := builder{opt: opt, files: map[string][]byte{}, hot: map[string]HotPostingCheckpoint{}}
	if previous != nil {
		b.priorHot = previous.Hot
		b.priorLexical = map[string]LexicalPostingCheckpoint{}
		for _, leaf := range previous.Lexical {
			b.priorLexical[leaf.Entry.Low] = leaf
		}
	}
	var err error
	root := format.FieldRoot{Name: f.Name, Documents: uint32(len(f.Lengths))}
	values := make([]format.DocValue, len(f.Lengths))
	for i, length := range f.Lengths {
		values[i] = format.DocValue{DocID: length.ID, WordCount: length.Words}
		root.TotalWords += uint64(length.Words)
	}
	var prior map[uint32]format.DirEntry
	if previous != nil {
		prior = previous.StatsBuckets
	}
	var buckets map[uint32]format.DirEntry
	var encoded int
	root.QueryStats, buckets, encoded, err = b.queryStatsIncremental(f.Profile, values, prior, oldLengths)
	if err != nil {
		return FieldTreeCheckpoint{}, err
	}
	if len(f.Terms) > 0 {
		root.Postings, err = b.postingTerms(f.Analyser, f.Profile, f.Terms)
		if err != nil {
			return FieldTreeCheckpoint{}, err
		}
	}
	return FieldTreeCheckpoint{Root: root, Files: b.files, StatsBuckets: buckets, StatsBucketsEncoded: encoded, Hot: b.hot, PostingBlocksEncoded: b.hotBlocksEncoded, Lexical: b.lexical, LexicalLeavesEncoded: b.lexicalLeavesEncoded}, nil
}
