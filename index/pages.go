package index

import (
	"cmp"
	"context"
	"slices"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

// PageInput supplies one live document's metadata for ProfileIndex columns and PageLeaf.
type PageInput struct {
	ID       uint32
	URL      string
	Fragment format.Descriptor
	Words    []uint32
	Present  []bool
}

// PagesLayout holds ProfileIndex scoring columns, field totals and the RolePages tree.
type PagesLayout struct {
	DocDeltas  []uint32
	URLRanks   []uint32
	FieldWords []uint32
	Fields     []format.Field
	Root       format.Root
	Objects    []tree.Object
}

// PagesCollection returns the RolePages collection for profile.
func PagesCollection(profile string) tree.Collection {
	return tree.Collection{Role: format.RolePages, Context: format.Context{Profile: profile}}
}

// BuildPagesLayout builds flat ProfileIndex columns and the RolePages fragment-descriptor tree.
func BuildPagesLayout(ctx context.Context, profile string, fieldNames []string, inputs []PageInput, reuse *tree.ReusePolicy, sink func(tree.Object) error) (PagesLayout, error) {
	if err := ctx.Err(); err != nil {
		return PagesLayout{}, err
	}
	fc := len(fieldNames)
	fields := make([]format.Field, fc)
	for i, name := range fieldNames {
		fields[i] = format.Field{Name: name}
	}
	if len(inputs) == 0 {
		return PagesLayout{
			DocDeltas:  []uint32{},
			URLRanks:   []uint32{},
			FieldWords: []uint32{},
			Fields:     fields,
			Root:       format.Root{Role: format.RolePages},
		}, nil
	}
	sorted := slices.Clone(inputs)
	slices.SortFunc(sorted, func(a, b PageInput) int { return cmp.Compare(a.ID, b.ID) })
	for i, p := range sorted {
		if i > 0 && sorted[i-1].ID == p.ID {
			return PagesLayout{}, invalid(format.CodeDuplicate, "duplicate page document ID")
		}
		if p.Fragment.Kind != format.KindFragment {
			return PagesLayout{}, invalid(format.CodeDescriptor, "page descriptor is not a fragment")
		}
		if len(p.Words) != fc {
			return PagesLayout{}, invalid(format.CodeInvalid, "page word-count width differs from fields")
		}
	}
	order := make([]int, len(sorted))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := sorted[order[i]], sorted[order[j]]
		if a.URL != b.URL {
			return a.URL < b.URL
		}
		return a.ID < b.ID
	})
	ranks := make([]uint32, len(sorted))
	for rank, idx := range order {
		ranks[idx] = uint32(rank)
	}

	n := len(sorted)
	docDeltas := make([]uint32, n)
	fieldWords := make([]uint32, n*fc)
	var prev uint32
	for i, p := range sorted {
		d := p.ID
		if i > 0 {
			d = p.ID - prev
		}
		prev = p.ID
		docDeltas[i] = d
		copy(fieldWords[i*fc:(i+1)*fc], p.Words)
		for fi, w := range p.Words {
			present := fi < 2 || w > 0
			if len(p.Present) == fc {
				present = fi < 2 || p.Present[fi]
			}
			if present {
				fields[fi].Documents++
			}
			fields[fi].TotalWords += uint64(w)
		}
	}

	col := PagesCollection(profile)
	var emitted map[format.Digest]tree.Object
	emitSink := sink
	if emitSink == nil {
		emitted = make(map[format.Digest]tree.Object)
		emitSink = func(o tree.Object) error {
			emitted[o.Descriptor.Digest] = o
			return nil
		}
	}
	at := 0
	root, err := tree.BuildLazyStream(ctx, col, reuse, func() (tree.LazyItem, bool, error) {
		if at >= len(sorted) {
			return tree.LazyItem{}, false, nil
		}
		p := sorted[at]
		at++
		row := format.PageRow{
			DocDelta:    p.ID,
			Digest:      p.Fragment.Digest,
			StoredSize:  p.Fragment.StoredSize,
			DecodedSize: p.Fragment.DecodedSize,
		}
		it, e := col.TrustedItem(row)
		if e != nil {
			return tree.LazyItem{}, false, e
		}
		dirty := reuse != nil && reuse.DirtyRange != nil && reuse.DirtyRange(it.Key(), it.Key())
		return tree.LazyItem{
			Key:         it.Key(),
			Dirty:       dirty,
			Size:        it.EncodedSize(),
			Materialise: func() (tree.Item, error) { return it, nil },
		}, true, nil
	}, emitSink)
	if err != nil {
		return PagesLayout{}, err
	}
	var objs []tree.Object
	if emitted != nil {
		objs = objectList(emitted)
	}
	return PagesLayout{
		DocDeltas:  docDeltas,
		URLRanks:   ranks,
		FieldWords: fieldWords,
		Fields:     fields,
		Root:       root,
		Objects:    objs,
	}, nil
}
