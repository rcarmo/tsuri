package state

import (
	"encoding/hex"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

const FieldTreesLayout = "tsuri-field-trees-v1"

// FieldTrees is a private candidate checkpoint, separate from published inventory.
type FieldAnalysis struct {
	Name     string            `json:"name"`
	Analysis analysis.Analysis `json:"analysis"`
}

type FieldDocumentAnalysis struct {
	Fingerprint string          `json:"fingerprint"`
	Fields      []FieldAnalysis `json:"fields"`
}

type FieldPostingBlock struct {
	Low        uint32               `json:"low"`
	High       uint32               `json:"high"`
	Leaf       *format.PostingsLeaf `json:"leaf"`
	Descriptor format.Descriptor    `json:"descriptor"`
	Stored     []byte               `json:"stored"`
}

type FieldLexicalLeaf struct {
	Entry  format.DirEntry `json:"entry"`
	Stored []byte          `json:"stored"`
}

type FieldTrees struct {
	Published      bool                                                 `json:"published,omitempty"`
	Layout         string                                               `json:"layout"`
	Metadata       []string                                             `json:"metadata"`
	Roots          map[string][]format.FieldRoot                        `json:"roots"`
	Objects        map[string]uint32                                    `json:"objects"`
	ProfileObjects map[string]map[string]uint32                         `json:"profile_objects,omitempty"`
	Documents      map[uint32]FieldDocumentAnalysis                     `json:"documents,omitempty"`
	FieldObjects   map[string]map[string]map[string]uint32              `json:"field_objects,omitempty"`
	LexicalLeaves  map[string]map[string][]FieldLexicalLeaf             `json:"lexical_leaves,omitempty"`
	HotBlocks      map[string]map[string]map[string][]FieldPostingBlock `json:"hot_blocks,omitempty"`
	StatsBuckets   map[string]map[string]map[uint32]format.DirEntry     `json:"stats_buckets,omitempty"`
}

func validateFieldTrees(f *FieldTrees) error {
	if f == nil {
		return nil
	}
	if f.Layout != FieldTreesLayout || len(f.Roots) == 0 || len(f.Objects) == 0 {
		return fail(CodeCorrupt, "invalid field tree checkpoint")
	}
	for i, name := range f.Metadata {
		if !format.FieldText(name) || name == "title" || (i > 0 && f.Metadata[i-1] >= name) {
			return fail(CodeCorrupt, "invalid searchable metadata %q", name)
		}
	}
	for profile, roots := range f.Roots {
		if !format.FieldText(profile) || len(roots) == 0 {
			return fail(CodeCorrupt, "invalid field profile %q", profile)
		}
		var documents uint32
		body, title := false, false
		for _, root := range roots {
			if root.Name == "body" {
				body, documents = true, root.Documents
			}
		}
		for i, root := range roots {
			if root.Documents > documents {
				return fail(CodeCorrupt, "field membership exceeds body documents")
			}
			if root.Name == "title" {
				title = true
				if root.Documents != documents {
					return fail(CodeCorrupt, "title membership differs from body")
				}
			}
			if !format.SearchFieldName(root.Name) || root.Documents == 0 || (i > 0 && roots[i-1].Name >= root.Name) {
				return fail(CodeCorrupt, "invalid field root %q", root.Name)
			}
			if strings.HasPrefix(root.Name, "meta:") {
				selected := false
				for _, name := range f.Metadata {
					if root.Name == "meta:"+name {
						selected = true
						break
					}
				}
				if !selected {
					return fail(CodeCorrupt, "unselected metadata root %q", root.Name)
				}
			}
			for j, d := range []format.Descriptor{root.QueryStats, root.Postings} {
				if j == 1 && d == (format.Descriptor{}) {
					continue
				}
				if d.Kind != format.KindDirectory || d.StoredSize == 0 || d.DecodedSize == 0 || d.StoredSize > format.MaxStoredSize || d.DecodedSize > format.MaxDecodedSize {
					return fail(CodeCorrupt, "invalid field descriptor")
				}
				if raw, err := hex.DecodeString(d.Digest); err != nil || len(raw) != 32 || strings.ToLower(d.Digest) != d.Digest {
					return fail(CodeCorrupt, "invalid field digest")
				}
				if f.Objects[d.Path()] != d.StoredSize {
					return fail(CodeCorrupt, "unsized field root %s", d.Path())
				}
			}
		}
		if !body || !title {
			return fail(CodeCorrupt, "profile %q lacks body or title", profile)
		}
	}
	if f.ProfileObjects != nil {
		if len(f.ProfileObjects) != len(f.Roots) {
			return fail(CodeCorrupt, "field profile inventory membership differs")
		}
		union := map[string]uint32{}
		for profile, objects := range f.ProfileObjects {
			roots, ok := f.Roots[profile]
			if !ok || len(objects) == 0 {
				return fail(CodeCorrupt, "invalid field profile inventory")
			}
			for path, size := range objects {
				if f.Objects[path] != size || size == 0 {
					return fail(CodeCorrupt, "field profile object differs")
				}
				union[path] = size
			}
			for _, root := range roots {
				for _, d := range []format.Descriptor{root.QueryStats, root.Postings} {
					if d != (format.Descriptor{}) && objects[d.Path()] != d.StoredSize {
						return fail(CodeCorrupt, "field root missing profile size")
					}
				}
			}
		}
		if len(union) != len(f.Objects) {
			return fail(CodeCorrupt, "extra field objects outside profiles")
		}
	}
	for path, size := range f.Objects {
		digest := strings.TrimSuffix(strings.TrimPrefix(path, "objects/"), ".cbor.gz")
		raw, err := hex.DecodeString(digest)
		if err != nil || len(raw) != 32 || path != "objects/"+digest+".cbor.gz" || strings.ToLower(digest) != digest || size == 0 || size > format.MaxStoredSize {
			return fail(CodeCorrupt, "invalid field object %q", path)
		}
	}
	return nil
}
