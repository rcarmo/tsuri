package index

import (
	"context"
	"math"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

// TermOccurrence is one analysed occurrence of a document field.
type TermOccurrence struct {
	ID, WordCount uint32
	Field         string
	Term          analysis.Term
}

// compareOccurrences orders occurrences by key then field, as the shared terms
// tree orders TermKey: keys contain no NUL, so the tuple and composite orders
// agree.
func compareOccurrences(a, b TermOccurrence) int {
	if c := strings.Compare(a.Term.Key, b.Term.Key); c != 0 {
		return c
	}
	return strings.Compare(a.Field, b.Field)
}

// BuildTermsStream assembles a profile's terms tree from occurrences ordered
// by key, field and document ID.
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
		if !validName(row.Field) || !validName(row.Term.Key) || !validName(row.Term.Surface) {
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
		postings := func() (format.Posting, bool, error) {
			if !same() {
				return format.Posting{}, false, nil
			}
			id, words, first := pending.ID, pending.WordCount, pending.Term
			if err := read(); err != nil {
				return format.Posting{}, false, err
			}
			doc := termDocument{words: words}
			if same() && pending.ID == id {
				doc.terms = append(doc.terms, first)
				for same() && pending.ID == id {
					if pending.WordCount != words {
						return format.Posting{}, false, invalid(format.CodeInvalid, "posting word counts differ")
					}
					doc.terms = append(doc.terms, pending.Term)
					if err := read(); err != nil {
						return format.Posting{}, false, err
					}
				}
			}
			if have && (compareOccurrences(pending, head) < 0 || same() && pending.ID < id) {
				return format.Posting{}, false, invalid(format.CodeOrder, "unordered occurrences")
			}
			observePosting(ctx, profile, field, id)
			var posting format.Posting
			var err error
			if len(doc.terms) == 0 {
				posting, err = singletons.posting(id, words, first)
			} else {
				posting, err = assemblePosting(id, &doc)
			}
			return posting, err == nil, err
		}
		inline := make([]format.Posting, 0)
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
			if count == math.MaxUint32 {
				return tree.Item{}, false, invalid(format.CodeOverflow, "too many postings")
			}
			if count > 0 && p.DocDelta <= last {
				return tree.Item{}, false, invalid(format.CodeOrder, "unordered posting IDs")
			}
			last = p.DocDelta
			delta := p
			if count > 0 {
				delta.DocDelta -= inline[len(inline)-1].DocDelta
			}
			size, err := delta.CBORSize()
			if err != nil {
				return tree.Item{}, false, err
			}
			inline = append(inline, p)
			count++
			inlineBytes += uint64(size)
			if inlineBytes+uint64(2+cborWidth(count)) > uint64(tree.InlineLimit) {
				chunked = true
				break
			}
		}
		term := format.Term{Key: key, Field: field}
		if !chunked {
			term.DF = count
			for i := len(inline) - 1; i > 0; i-- {
				inline[i].DocDelta -= inline[i-1].DocDelta
			}
			term.Body.Postings = inline
		} else {
			pc := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: field, Key: key}}
			at := 0
			root, err := tree.BuildStream(ctx, pc, func() (tree.Item, bool, error) {
				var p format.Posting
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
					if p.DocDelta <= last {
						return tree.Item{}, false, invalid(format.CodeOrder, "unordered posting IDs")
					}
					last = p.DocDelta
					count++
				}
				item, err := pc.TrustedItem(p)
				return item, err == nil, err
			}, sink)
			if err != nil {
				return tree.Item{}, false, err
			}
			term.DF = count
			term.Body = format.PostingBody{Chunked: true, Root: root}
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
