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
	b := builder{opt: opt, files: map[string][]byte{}}
	roots := make([]format.FieldRoot, 0, len(fields))
	for _, f := range fields {
		root := format.FieldRoot{Name: f.Name, Documents: uint32(len(f.Lengths))}
		values := make([]format.DocValue, len(f.Lengths))
		for i, length := range f.Lengths {
			values[i] = format.DocValue{DocID: length.ID, WordCount: length.Words}
			root.TotalWords += uint64(length.Words)
		}
		root.QueryStats, err = b.queryStats(f.Profile, values)
		if err != nil {
			return nil, nil, err
		}
		if len(f.Terms) > 0 {
			root.Postings, err = b.postingTerms(f.Analyser, f.Profile, f.Terms)
			if err != nil {
				return nil, nil, err
			}
		}
		roots = append(roots, root)
	}
	return roots, b.files, nil
}
