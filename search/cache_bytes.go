package search

import (
	"unsafe"

	"gitea.local/rcarmo/tsuri/format"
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
		n += int64(len(e.Low.Text) + len(e.Low.Digest) + len(e.High.Text) + len(e.High.Digest) + len(e.Child.Digest))
	}
	return n
}
func postingsBytes(v []format.Posting) int64 {
	n := sliceBytes(v)
	for _, p := range v {
		n += sliceBytes(p.Runs)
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

func recordBytes(rec format.Record) int64 {
	switch r := rec.(type) {
	case *format.ProfileIndex:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.Analyser)+len(r.Ranking)+len(r.Name))
		n += sliceBytes(r.Fields) + entriesBytes(r.Terms.Entries) + entriesBytes(r.Filters.Entries) + entriesBytes(r.Pages.Entries) + sliceBytes(r.Sorts)
		for _, f := range r.Fields {
			n += int64(len(f.Name))
		}
		for _, s := range r.Sorts {
			n += int64(len(s.Field)) + entriesBytes(s.Root.Entries)
		}
		n += sliceBytes(r.DocDeltas) + sliceBytes(r.URLRanks) + sliceBytes(r.FieldWords)
		n += int64(len(r.DocDeltas)) * int64(unsafe.Sizeof(format.Page{}))
		return n
	case *format.Node:
		return int64(unsafe.Sizeof(*r)) + entriesBytes(r.Entries)
	case *format.TermLeaf:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.Analyser)+len(r.Profile)) + sliceBytes(r.Terms)
		for _, term := range r.Terms {
			n += int64(len(term.Key)) + stringsBytes(term.Surfaces) + postingsBytes(term.Body.Postings) + entriesBytes(term.Body.Root.Entries) + sliceBytes(term.Body.SummaryDocs) + sliceBytes(term.Body.SummaryPrimary) + sliceBytes(term.Body.SummaryVariant)
		}
		return n
	case *format.PostingChunk:
		return int64(unsafe.Sizeof(*r)) + int64(len(r.Analyser)+len(r.Profile)+len(r.Key)) + stringsBytes(r.Surfaces) + postingsBytes(r.Postings)
	case *format.FilterLeaf:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)) + sliceBytes(r.Memberships)
		for _, v := range r.Memberships {
			n += int64(len(v.Field)+len(v.Value)) + sliceBytes(v.Body.Docs) + entriesBytes(v.Body.Root.Entries)
		}
		return n
	case *format.MemberChunk:
		return int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)+len(r.Field)+len(r.Value)) + sliceBytes(r.Docs)
	case *format.SortLeaf:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)+len(r.Field)) + sliceBytes(r.Rows)
		for _, row := range r.Rows {
			n += int64(len(row.Value))
		}
		return n
	case *format.PageLeaf:
		return int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)) + sliceBytes(r.Pages) + int64(len(r.Pages))*64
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
