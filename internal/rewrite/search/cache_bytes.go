package search

import (
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"unsafe"
)

func sliceBytes[T any](v []T) int64 { var item T; return int64(cap(v)) * int64(unsafe.Sizeof(item)) }
func stringsBytes(v []string) int64 {
	n := sliceBytes(v)
	for _, s := range v {
		n += int64(len(s))
	}
	return n
}
func entriesBytes(v []format.Entry) int64 {
	n := sliceBytes(v)
	for _, e := range v {
		n += int64(len(e.Low.Text)+len(e.Low.Digest)+len(e.High.Text)+len(e.High.Digest)+len(e.Child.Digest)) + sliceBytes(e.Aggregate)
	}
	return n
}
func postingsBytes(v []format.Posting) int64 {
	n := sliceBytes(v)
	for _, p := range v {
		n += stringsBytes(p.Surfaces) + sliceBytes(p.Runs)
		for _, run := range p.Runs {
			n += sliceBytes(run.Positions)
		}
	}
	return n
}
func filtersBytes(v []format.Filter) int64 {
	n := sliceBytes(v)
	for _, f := range v {
		n += int64(len(f.Field)) + stringsBytes(f.Values)
	}
	return n
}

// recordBytes accounts the decoded public object graph without visiting each
// position. Unknown and private records cannot enter the decoded cache.
func recordBytes(rec format.Record) int64 {
	switch r := rec.(type) {
	case *format.Node:
		return int64(unsafe.Sizeof(*r)) + entriesBytes(r.Entries)
	case *format.TermLeaf:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.Analyser)+len(r.Profile)+len(r.Field)) + sliceBytes(r.Terms)
		for _, term := range r.Terms {
			n += int64(len(term.Key)) + postingsBytes(term.Body.Postings) + entriesBytes(term.Body.Root.Entries)
		}
		return n
	case *format.PostingChunk:
		return int64(unsafe.Sizeof(*r)) + int64(len(r.Analyser)+len(r.Profile)+len(r.Field)+len(r.Key)) + postingsBytes(r.Postings)
	case *format.FilterLeaf:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)) + sliceBytes(r.Memberships)
		for _, v := range r.Memberships {
			n += int64(len(v.Field)+len(v.Value)) + sliceBytes(v.Body.Docs) + entriesBytes(v.Body.Root.Entries)
		}
		return n
	case *format.MemberChunk:
		return int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)+len(r.Field)+len(r.Value)) + sliceBytes(r.Docs)
	case *format.StatsLeaf:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)) + sliceBytes(r.Rows)
		for _, row := range r.Rows {
			n += sliceBytes(row.Fields)
		}
		return n
	case *format.ValuesLeaf:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)) + sliceBytes(r.Rows)
		for _, row := range r.Rows {
			n += int64(len(row.URL) + len(row.Fragment.Digest))
		}
		return n
	case *format.SortLeaf:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)+len(r.Field)) + sliceBytes(r.Rows)
		for _, row := range r.Rows {
			n += int64(len(row.Value))
		}
		return n
	case *format.Fragment:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.URL)+len(r.Title)+len(r.Text)) + sliceBytes(r.Spans) + sliceBytes(r.Anchors) + sliceBytes(r.Meta) + filtersBytes(r.Filters)
		for _, a := range r.Anchors {
			n += int64(len(a.ID) + len(a.Element) + len(a.Text))
		}
		for _, m := range r.Meta {
			n += int64(len(m.Key) + len(m.Value))
		}
		return n
	}
	return -1
}
