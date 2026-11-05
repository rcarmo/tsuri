package index

import (
	"context"
	"math"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/fxamacker/cbor/v2"
)

var streamPostingEncoder = func() cbor.EncMode {
	options := cbor.CoreDetEncOptions()
	options.NilContainers = cbor.NilContainerAsEmpty
	mode, err := options.EncMode()
	if err != nil {
		panic(err)
	}
	return mode
}()

// TermOccurrence is one analysed occurrence belonging to a document.
type TermOccurrence struct {
	ID, WordCount uint32
	Term          analysis.Term
}

// BuildTermsStream assembles one field from ordered occurrences.
func BuildTermsStream(ctx context.Context, profile, field string, next func() (TermOccurrence, bool, error), sink func(tree.Object) error) (format.Root, error) {
	if err := ctx.Err(); err != nil {
		return format.Root{}, err
	}
	if !validName(profile) || !validName(field) || next == nil || sink == nil {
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
	collection := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: field}}
	previousKey := ""
	nextTerm := func() (tree.Item, bool, error) {
		if !have && !done {
			if err := read(); err != nil {
				return tree.Item{}, false, err
			}
		}
		if !have {
			return tree.Item{}, false, nil
		}
		key := pending.Term.Key
		if previousKey != "" && strings.Compare(previousKey, key) >= 0 {
			return tree.Item{}, false, invalid(format.CodeOrder, "unordered retrieval keys")
		}
		previousKey = key
		postings := func() (format.Posting, bool, error) {
			if !have || pending.Term.Key != key {
				return format.Posting{}, false, nil
			}
			id, words := pending.ID, pending.WordCount
			doc := termDocument{words: words}
			for have && pending.Term.Key == key && pending.ID == id {
				if pending.WordCount != words {
					return format.Posting{}, false, invalid(format.CodeInvalid, "posting word counts differ")
				}
				doc.terms = append(doc.terms, pending.Term)
				if err := read(); err != nil {
					return format.Posting{}, false, err
				}
			}
			if have && (strings.Compare(pending.Term.Key, key) < 0 || pending.Term.Key == key && pending.ID < id) {
				return format.Posting{}, false, invalid(format.CodeOrder, "unordered occurrences")
			}
			observePosting(ctx, profile, field, id)
			posting, err := assemblePosting(id, &doc)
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
			raw, err := streamPostingEncoder.Marshal(delta)
			if err != nil {
				return tree.Item{}, false, err
			}
			inline = append(inline, p)
			count++
			inlineBytes += uint64(len(raw))
			if inlineBytes+uint64(2+cborWidth(count)) > tree.InlineLimit {
				chunked = true
				break
			}
		}
		term := format.Term{Key: key}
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
				item, err := pc.Item(p)
				return item, err == nil, err
			}, sink)
			if err != nil {
				return tree.Item{}, false, err
			}
			term.DF = count
			term.Body = format.PostingBody{Chunked: true, Root: root}
		}
		item, err := collection.Item(term)
		return item, err == nil, err
	}
	return tree.BuildStream(ctx, collection, nextTerm, sink)
}
