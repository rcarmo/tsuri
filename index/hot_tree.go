package index

import (
	"fmt"

	"gitea.local/rcarmo/tsuri/format"
)

// PostingTree is the immutable closure of one logical hot key.
type PostingTree struct {
	Root  format.Descriptor
	Files map[string][]byte
}

// AssemblePostings builds the exact-key wrapper and stable document tree.
// Selection of hot keys and public schema admission remain the caller's work.
func AssemblePostings(analyser, profile string, term format.TermPostings, leafBytes, docsPerLeaf, fanout int) (*PostingTree, error) {
	if fanout < 2 || fanout > 4096 {
		return nil, fmt.Errorf("index: invalid postings directory fanout")
	}
	blocks, err := PartitionPostings(analyser, profile, term, leafBytes, docsPerLeaf)
	if err != nil {
		return nil, err
	}
	var count uint64
	for _, block := range blocks {
		count += uint64(len(block.Leaf.Terms[0].Docs))
	}
	if count == 0 || count > uint64(^uint32(0)) || count != uint64(len(term.Docs)) {
		return nil, fmt.Errorf("index: invalid hot-key document count")
	}
	b := &builder{opt: Options{Fanout: fanout}, files: map[string][]byte{}}
	entries := make(map[uint32]format.DirEntry, len(blocks))
	for _, block := range blocks {
		d := block.Descriptor
		b.files[d.Path()] = block.Stored
		entries[block.Low] = format.DirEntry{Low: DocKey(block.Low), High: DocKey(block.High), Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
	}
	// Group absolute numeric prefixes, including inside a split document bucket.
	// Ordinal grouping would rewrite unrelated subtrees after an insertion.
	directory, err := b.numericDirectory(entries, true)
	if err != nil {
		return nil, err
	}
	root, err := b.put(&format.PostingsRoot{Analyser: analyser, Profile: profile, Key: term.Key, DF: uint32(count), Blocks: format.PostingsDirectory{Kind: directory.Kind, Digest: directory.Digest, StoredSize: directory.StoredSize, DecodedSize: directory.DecodedSize}})
	if err != nil {
		return nil, err
	}
	return &PostingTree{Root: root, Files: b.files}, nil
}
