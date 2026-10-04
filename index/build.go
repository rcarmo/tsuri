package index

import (
	"errors"
	"fmt"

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

// Build analyses docs and encodes a complete generation.
func Build(docs []Document, opt Options) (*Output, error) {
	return nil, errors.New("index: build not implemented")
}

// DocKey writes a document ID as a directory range key.
func DocKey(id uint32) string { return fmt.Sprintf("%010d", id) }

// Write writes the generation under root.
func (o *Output) Write(root string) error { return errors.New("index: write not implemented") }
