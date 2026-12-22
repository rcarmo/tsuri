package index

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strconv"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

// TermOccurrence is one analysed occurrence of a document field.
type TermOccurrence struct {
	ID, WordCount uint32
	Field         uint8
	Term          analysis.Term
}

func compareOccurrences(a, b TermOccurrence) int {
	if c := strings.Compare(a.Term.Key, b.Term.Key); c != 0 {
		return c
	}
	return cmp.Compare(a.Field, b.Field)
}

func packedPostingSize(key string, surfs []string, docDelta uint32, runs []format.DocRun) int {
	// Posting array(2): DocDelta + Runs array
	n := 1 + cborWidth(docDelta) + cborWidth(uint32(len(runs)))
	for _, r := range runs {
		var sidx uint32
		if r.Surface != key {
			pos, _ := slices.BinarySearch(surfs, r.Surface)
			sidx = uint32(pos + 1)
		}
		// Run array(4): Weight, Flags, Surface, Positions
		n += 1 + cborWidth(uint32(r.Weight)) + cborWidth(uint32(r.Flags)) + cborWidth(sidx) + cborWidth(uint32(len(r.Positions)))
		for _, p := range r.Positions {
			n += cborWidth(p)
		}
	}
	return n
}

func recomputeInlineBytes(key string, surfs []string, inline []format.DocPosting) uint64 {
	var total uint64
	var prev uint32
	for i, dp := range inline {
		d := dp.DocID
		if i > 0 {
			d = dp.DocID - prev
		}
		prev = dp.DocID
		total += uint64(packedPostingSize(key, surfs, d, dp.Runs))
	}
	return total
}

func BuildTermsStream(ctx context.Context, profile string, next func() (TermOccurrence, bool, error), sink func(tree.Object) error) (format.Root, error) {
	return BuildTermsStreamObserved(ctx, profile, next, sink, nil)
}

func BuildTermsStreamObserved(ctx context.Context, profile string, next func() (TermOccurrence, bool, error), sink func(tree.Object) error, onTerm func(format.Term) error) (format.Root, error) {
	if err := ctx.Err(); err != nil {
		return format.Root{}, err
	}
	if !validName(profile) || next == nil || sink == nil {
		return format.Root{}, invalid(format.CodeInvalid, "invalid field context or stream")
	}
	var pending TermOccurrence
	var have, done bool
	read := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, ok, err := next()
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if !ok {
			done, have = true, false
			return nil
		}
		if !validName(row.Term.Key) || !validName(row.Term.Surface) {
			return invalid(format.CodeInvalid, "invalid retrieval key or surface")
		}
		if row.Term.Position >= row.WordCount {
			return invalid(format.CodeInvalidSpan, "term position outside field")
		}
		if _, err = termFlags(row.Term); err != nil {
			return err
		}
		pending, have = row, true
		return nil
	}
	collection := TermsCollection(profile)
	var singletons singletonArena
	var previous TermOccurrence
	started := false
	nextTerm := func() (tree.Item, bool, error) {
		if !have && !done {
			if err := read(); err != nil {
				return tree.Item{}, false, err
			}
		}
		if !have {
			return tree.Item{}, false, nil
		}
		key, field := pending.Term.Key, pending.Field
		head := pending
		if started && compareOccurrences(previous, head) >= 0 {
			return tree.Item{}, false, invalid(format.CodeOrder, "unordered retrieval keys")
		}
		previous, started = head, true
		same := func() bool { return have && pending.Term.Key == key && pending.Field == field }
		postings := func() (format.DocPosting, bool, error) {
			if !same() {
				return format.DocPosting{}, false, nil
			}
			id, words, first := pending.ID, pending.WordCount, pending.Term
			if err := read(); err != nil {
				return format.DocPosting{}, false, err
			}
			doc := termDocument{words: words}
			if same() && pending.ID == id {
				doc.terms = append(doc.terms, first)
				for same() && pending.ID == id {
					if pending.WordCount != words {
						return format.DocPosting{}, false, invalid(format.CodeInvalid, "posting word counts differ")
					}
					doc.terms = append(doc.terms, pending.Term)
					if err := read(); err != nil {
						return format.DocPosting{}, false, err
					}
				}
			}
			if have && (compareOccurrences(pending, head) < 0 || same() && pending.ID < id) {
				return format.DocPosting{}, false, invalid(format.CodeOrder, "unordered occurrences")
			}
			observePosting(ctx, profile, field, id)
			var posting format.DocPosting
			var err error
			if len(doc.terms) == 0 {
				posting, err = singletons.posting(id, first)
			} else {
				posting, err = assembleDocPosting(id, key, &doc)
			}
			return posting, err == nil, err
		}

		inline := make([]format.DocPosting, 0)
		var inlineSurfs []string
		var inlineBytes uint64
		var count uint32
		var last uint32
		chunked := false
		for {
			p, ok, err := postings()
			if err != nil {
				return tree.Item{}, false, err
			}
			if !ok {
				break
			}
			for _, r := range p.Runs {
				if uint64(len(r.Positions)) > 131072 {
					return tree.Item{}, false, invalid(format.CodeMalformed, "oversized run positions")
				}
			}
			if count == math.MaxUint32 {
				return tree.Item{}, false, invalid(format.CodeOverflow, "too many postings")
			}
			if count > 0 && p.DocID <= last {
				return tree.Item{}, false, invalid(format.CodeOrder, "unordered posting IDs")
			}
			docDelta := p.DocID
			if count > 0 {
				docDelta -= last
			}
			last = p.DocID
			surfChanged := false
			for _, r := range p.Runs {
				if r.Surface != key {
					pos, found := slices.BinarySearch(inlineSurfs, r.Surface)
					if !found {
						inlineSurfs = slices.Insert(inlineSurfs, pos, r.Surface)
						surfChanged = true
					}
				}
			}
			inline = append(inline, p)
			count++
			if surfChanged {
				inlineBytes = recomputeInlineBytes(key, inlineSurfs, inline)
			} else {
				inlineBytes += uint64(packedPostingSize(key, inlineSurfs, docDelta, p.Runs))
			}
			if inlineBytes+uint64(2+cborWidth(count)) > uint64(tree.InlineLimit) {
				chunked = true
				break
			}
		}

		term := format.Term{Key: key, Field: field}
		if !chunked {
			surfs, packed, err := format.PackPostings(key, inline, true)
			if err != nil {
				return tree.Item{}, false, err
			}
			term.DF = count
			term.Surfaces = surfs
			term.Body.Postings = packed
		} else {
			pc := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: strconv.FormatUint(uint64(field), 10), Key: key}}
			sDocs := make([]uint32, 0, len(inline)*2)
			sPrim := make([]uint32, 0, len(inline)*2)
			sVar := make([]uint32, 0, len(inline)*2)
			var prevSumID uint32
			at := 0
			root, err := tree.BuildStream(ctx, pc, func() (tree.Item, bool, error) {
				var p format.DocPosting
				if at < len(inline) {
					p = inline[at]
					at++
				} else {
					var ok bool
					var err error
					p, ok, err = postings()
					if err != nil || !ok {
						return tree.Item{}, false, err
					}
					if count == math.MaxUint32 {
						return tree.Item{}, false, invalid(format.CodeOverflow, "too many postings")
					}
					if p.DocID <= last {
						return tree.Item{}, false, invalid(format.CodeOrder, "unordered posting IDs")
					}
					last = p.DocID
					count++
				}
				d := p.DocID
				if len(sDocs) > 0 {
					d = p.DocID - prevSumID
				}
				prevSumID = p.DocID
				pr, vr := format.DocPostingWeights(p)
				sDocs = append(sDocs, d)
				sPrim = append(sPrim, pr)
				sVar = append(sVar, vr)
				item, err := pc.TrustedItem(p)
				return item, err == nil, err
			}, sink)
			if err != nil {
				return tree.Item{}, false, err
			}
			term.DF = count
			term.Surfaces = []string{}
			term.Body = format.PostingBody{Chunked: true, Root: root, SummaryDocs: sDocs, SummaryPrimary: sPrim, SummaryVariant: sVar}
		}
		if onTerm != nil {
			if err := onTerm(term); err != nil {
				return tree.Item{}, false, err
			}
		}
		item, err := collection.TrustedItem(term)
		return item, err == nil, err
	}
	return tree.BuildStream(ctx, collection, nextTerm, sink)
}
