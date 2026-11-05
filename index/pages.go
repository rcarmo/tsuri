package index

import (
	"cmp"
	"slices"

	"gitea.local/rcarmo/tsuri/format"
)

// PageChange replaces or removes one document's fragment in a page table.
// A nil Fragment removes the document.
type PageChange struct {
	ID       uint32
	Fragment *format.Descriptor
}

// EditPages applies changes to parent and returns a new ascending table.
// The result is never nil, so it encodes and compares like a decoded table.
func EditPages(parent []format.Page, changes []PageChange) ([]format.Page, error) {
	changes = slices.Clone(changes)
	slices.SortFunc(changes, func(a, b PageChange) int { return cmp.Compare(a.ID, b.ID) })
	out := make([]format.Page, 0, len(parent)+len(changes))
	i := 0
	for j, change := range changes {
		if j > 0 && changes[j-1].ID == change.ID {
			return nil, invalid(format.CodeDuplicate, "duplicate page change")
		}
		for i < len(parent) && parent[i].ID < change.ID {
			out = append(out, parent[i])
			i++
		}
		if i < len(parent) && parent[i].ID == change.ID {
			i++
		}
		if change.Fragment != nil {
			d := *change.Fragment
			if d.Kind != format.KindFragment {
				return nil, invalid(format.CodeDescriptor, "page change is not a fragment")
			}
			out = append(out, format.Page{ID: change.ID, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize})
		}
	}
	return append(out, parent[i:]...), nil
}
