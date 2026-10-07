package index

import (
	"fmt"
	"reflect"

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
	out, err := AssemblePostingsIncremental(analyser, profile, term, Options{LeafBytes: leafBytes, DocsPerLeaf: docsPerLeaf, Fanout: fanout}, nil)
	return out.Tree, err
}

// HotPostingCheckpoint contains independently owned canonical block records.
// Tree.Files excludes reused blocks.
type HotPostingCheckpoint struct {
	Tree                   *PostingTree
	Blocks                 []PostingBlock
	BlocksEncoded          int
	Options                Options
	Analyser, Profile, Key string
}

// AssemblePostingsIncremental validates prior canonical blocks before reuse.
// Partition derivation still visits the term; only block encoding is incremental.
func AssemblePostingsIncremental(analyser, profile string, term format.TermPostings, opt Options, previous *HotPostingCheckpoint) (HotPostingCheckpoint, error) {
	leafBytes, docsPerLeaf, fanout := opt.LeafBytes, opt.DocsPerLeaf, opt.Fanout
	if fanout < 2 || fanout > 4096 {
		return HotPostingCheckpoint{}, fmt.Errorf("index: invalid postings directory fanout")
	}
	prior := map[uint32]PostingBlock{}
	if previous != nil && previous.Options == opt && previous.Analyser == analyser && previous.Profile == profile && previous.Key == term.Key {
		for _, block := range previous.Blocks {
			if block.Leaf == nil {
				return HotPostingCheckpoint{}, fmt.Errorf("index: missing checkpoint leaf")
			}
			decoded, err := format.DecodeRecord(block.Descriptor, block.Stored)
			if err != nil || !reflect.DeepEqual(decoded, block.Leaf) {
				return HotPostingCheckpoint{}, fmt.Errorf("index: invalid checkpoint block")
			}
			if block.Leaf.Analyser != analyser || block.Leaf.Profile != profile || len(block.Leaf.Terms) != 1 || block.Leaf.Terms[0].Key != term.Key {
				return HotPostingCheckpoint{}, fmt.Errorf("index: checkpoint block identity")
			}
			postings := block.Leaf.Terms[0].Docs
			if len(postings) == 0 {
				return HotPostingCheckpoint{}, fmt.Errorf("index: empty checkpoint block")
			}
			var high uint64
			for _, doc := range postings {
				high += uint64(doc.DocDelta)
			}
			if postings[0].DocDelta != block.Low || high != uint64(block.High) {
				return HotPostingCheckpoint{}, fmt.Errorf("index: checkpoint block bounds")
			}
			if _, exists := prior[block.Low]; exists {
				return HotPostingCheckpoint{}, fmt.Errorf("index: duplicate checkpoint block")
			}
			prior[block.Low] = block
		}
	}
	blocks, err := partitionPostingsReuse(analyser, profile, term, leafBytes, docsPerLeaf, prior)
	if err != nil {
		return HotPostingCheckpoint{}, err
	}
	var count uint64
	for _, block := range blocks {
		count += uint64(len(block.Leaf.Terms[0].Docs))
	}
	if count == 0 || count > uint64(^uint32(0)) || count != uint64(len(term.Docs)) {
		return HotPostingCheckpoint{}, fmt.Errorf("index: invalid hot-key document count")
	}
	b := &builder{opt: Options{Fanout: fanout}, files: map[string][]byte{}}
	encoded := 0
	entries := make(map[uint32]format.DirEntry, len(blocks))
	for _, block := range blocks {
		d := block.Descriptor
		if !block.reused {
			b.files[d.Path()] = block.Stored
			encoded++
		}
		entries[block.Low] = format.DirEntry{Low: DocKey(block.Low), High: DocKey(block.High), Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
	}
	// Group absolute numeric prefixes, including inside a split document bucket.
	// Ordinal grouping would rewrite unrelated subtrees after an insertion.
	directory, err := b.numericDirectory(entries, true)
	if err != nil {
		return HotPostingCheckpoint{}, err
	}
	root, err := b.put(&format.PostingsRoot{Analyser: analyser, Profile: profile, Key: term.Key, DF: uint32(count), Blocks: format.PostingsDirectory{Kind: directory.Kind, Digest: directory.Digest, StoredSize: directory.StoredSize, DecodedSize: directory.DecodedSize}})
	if err != nil {
		return HotPostingCheckpoint{}, err
	}
	return HotPostingCheckpoint{Tree: &PostingTree{Root: root, Files: b.files}, Blocks: blocks, BlocksEncoded: encoded, Options: opt, Analyser: analyser, Profile: profile, Key: term.Key}, nil
}
