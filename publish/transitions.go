package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/internal/documentrecord"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

type verifiedChange struct {
	ID            uint32
	Before, After *format.DocRecord
	Analysis      *index.DocumentAnalysis
	Input         *build.Document
	InputKey      string
}
type privateProof struct {
	Changes               []verifiedChange
	Docs, Keys, URLs      tree.Result
	HoldersRead, Analysed uint64
}

// checkPrivate derives document contributions and private roots from the
// published parent and owned changes. It does not certify the public delta.
func checkPrivate(ctx context.Context, fetch tree.Fetch, p *build.Plan, e envelope) (proof privateProof, resultErr error) {
	if err := ctx.Err(); err != nil {
		return proof, err
	}
	var records *documentrecord.Spool
	if p.Spooled() && p.Parent == nil {
		var err error
		records, err = documentrecord.New("")
		if err != nil {
			return proof, err
		}
		defer func() {
			resultErr = errors.Join(resultErr, records.Close())
		}()
	}
	base := state.Pointer{Docs: state.Root(format.Root{Role: format.RoleDocs}), Keys: state.Root(format.Root{Role: format.RoleKeys}), URLs: state.Root(format.Root{Role: format.RoleKeys})}
	if p.Parent != nil {
		base = p.Parent.Pointer
	}
	changedConfig := p.Parent != nil && !sameConfig(base.Config, p.Pointer.Config)
	dc, kc := privateTree(format.RoleDocs), privateTree(format.RoleKeys)
	inputs := map[string]build.Change{}
	for _, c := range e.changes.Changes {
		key := c.Remove
		if c.Upsert != nil {
			key = c.Upsert.SourceKey
		}
		inputs[key] = c
	}
	if e.changes.Complete && p.Parent != nil {
		err := tree.Walk(ctx, fetch, kc, base.Keys.Native(), nil, func(item tree.Item) (bool, error) {
			value, err := kc.Value(item)
			if err != nil {
				return false, err
			}
			key := value.(format.KeyRow).SourceKey
			if _, found := inputs[key]; !found {
				inputs[key] = build.Change{Remove: key}
			}
			return true, nil
		})
		if err != nil {
			return proof, err
		}
	}
	type request struct {
		before *format.DocRecord
		doc    *build.Document
		fp     format.Digest
		key    string
	}
	requests := []request{}
	keys := make([]string, 0, len(inputs))
	for key := range inputs {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	removed, live := map[string]uint32{}, map[string]uint32{}
	incoming := []string{}
	for _, key := range keys {
		c := inputs[key]
		value, found, err := privateValue(ctx, fetch, kc, base.Keys.Native(), format.TextKey(key))
		if err != nil {
			return proof, err
		}
		var old *format.DocRecord
		if found {
			id := value.(format.KeyRow).DocID
			v, ok, err := privateValue(ctx, fetch, dc, base.Docs.Native(), format.IDKey(id))
			if err != nil {
				return proof, err
			}
			if !ok {
				return proof, invalid("published source holder has no document")
			}
			row := v.(format.DocRecord)
			if row.SourceKey != key || row.DocID != id || uint64(id) >= base.IDs.Next {
				return proof, invalid("published holder identity differs")
			}
			old = &row
			proof.HoldersRead++
		}
		r := request{before: old, doc: c.Upsert, key: key}
		if c.Upsert == nil {
			if old == nil {
				continue
			}
			removed[key] = old.DocID
		} else {
			doc := c.Upsert
			if p.Spooled() {
				original, err := p.SpooledChange(ctx, key)
				if err != nil {
					return proof, err
				}
				if original.Upsert == nil || original.Upsert.SourceKey != key || original.Upsert.URL != doc.URL || original.Upsert.Title != doc.Title {
					return proof, invalid("spooled input identity differs from plan")
				}
				doc = original.Upsert
			}
			fp, err := build.Fingerprint(p.Pointer.Config, *doc)
			if err != nil {
				return proof, err
			}
			r.fp = fp
			if old != nil {
				live[key] = old.DocID
				if old.Fingerprint == fp && !changedConfig {
					continue
				}
			}
			incoming = append(incoming, key)
		}
		requests = append(requests, r)
	}
	if p.Unchanged && (len(requests) != 0 || changedConfig) {
		return proof, invalid("unchanged plan has effective input changes")
	}
	registry, err := base.IDs.Release(p.Pointer.Revision, removed)
	if err != nil {
		return proof, err
	}
	retained := make([]uint64, 0, len(base.Retained))
	for _, g := range base.Retained {
		retained = append(retained, g.Revision)
	}
	registry, assigned, err := registry.Allocate(incoming, live, retained)
	if err != nil {
		return proof, err
	}
	if !sameJSON(registry, p.Pointer.IDs) {
		return proof, invalid("candidate ID allocation differs from published retention")
	}
	docEdits, keyEdits := []tree.Mutation{}, []tree.Mutation{}
	for _, r := range requests {
		change := verifiedChange{Before: r.before}
		if r.before != nil {
			change.ID = r.before.DocID
		}
		if r.doc != nil {
			doc := r.doc
			if p.Spooled() {
				original, err := p.SpooledChange(ctx, r.key)
				if err != nil {
					return proof, err
				}
				if original.Upsert == nil || original.Upsert.SourceKey != r.key || original.Upsert.URL != doc.URL || original.Upsert.Title != doc.Title {
					return proof, invalid("spooled input identity differs from plan")
				}
				doc = original.Upsert
				fingerprint, err := build.Fingerprint(p.Pointer.Config, *doc)
				if err != nil || fingerprint != r.fp {
					return proof, invalid("spooled input changed during verification")
				}
			}
			change.ID = assigned[r.key]
			if r.before == nil {
				_, occupied, err := privateValue(ctx, fetch, dc, base.Docs.Native(), format.IDKey(change.ID))
				if err != nil {
					return proof, err
				}
				if occupied {
					return proof, invalid("allocated ID is already published")
				}
			}
			a, err := index.AnalyseDocument(ctx, analysis.ProfileFor(doc.Extraction.Language).Name, p.Pointer.Config.Metadata, index.Document{ID: change.ID, URL: doc.URL, Title: doc.Title, Extraction: doc.Extraction})
			if err != nil {
				return proof, err
			}
			proof.Analysed++
			if p.Parent == nil {
				if p.Spooled() {
					change.InputKey = r.key
				} else {
					change.Input = r.doc
				}
				for i := range a.Fields {
					a.Fields[i].Analysis.Terms = nil
				}
			}
			change.Analysis = &a
			c := a.Contribution
			change.After = &format.DocRecord{DocID: change.ID, SourceKey: r.key, Fingerprint: r.fp, Profile: analysis.ProfileFor(doc.Extraction.Language).Name, URL: doc.URL, FieldKeys: c.FieldKeys, Filters: c.Filters, Sorts: c.Sorts, Fragment: c.Fragment}
		}
		if records != nil {
			if change.After == nil {
				return proof, invalid("initial verification requires new input")
			}
			if err := records.Append(ctx, *change.After); err != nil {
				return proof, err
			}
			change.After.FieldKeys = nil
			change.Analysis.Contribution.FieldKeys = nil
		} else {
			m := tree.Mutation{Key: format.IDKey(change.ID)}
			if change.After != nil {
				item, err := dc.Item(*change.After)
				if err != nil {
					return proof, err
				}
				m.Item = &item
			}
			docEdits = append(docEdits, m)
		}
		if change.After == nil {
			keyEdits = append(keyEdits, tree.Mutation{Key: format.TextKey(r.key)})
		} else if change.Before == nil {
			item, err := kc.Item(format.KeyRow{SourceKey: r.key, DocID: change.ID})
			if err != nil {
				return proof, err
			}
			keyEdits = append(keyEdits, tree.Mutation{Key: item.Key(), Item: &item})
		}
		proof.Changes = append(proof.Changes, change)
	}
	urls, err := expectedURLs(ctx, fetch, base.URLs.Native(), proof.Changes)
	if err != nil {
		return proof, err
	}
	for _, m := range [][]tree.Mutation{docEdits, keyEdits, urls} {
		slices.SortFunc(m, func(a, b tree.Mutation) int { return format.Compare(a.Key, b.Key) })
	}
	if records == nil {
		proof.Docs, err = tree.Edit(ctx, fetch, dc, base.Docs.Native(), docEdits)
	} else {
		if err = records.Seal(); err == nil {
			var next func() (tree.Item, bool, error)
			var closeSource func() error
			next, closeSource, err = records.Source(ctx)
			if err == nil {
				proof.Docs.Root, err = tree.BuildStream(ctx, dc, next, func(object tree.Object) error {
					proof.Docs.Objects = append(proof.Docs.Objects, object)
					return nil
				})
				err = errors.Join(err, closeSource())
			}
		}
	}
	if err != nil {
		return proof, err
	}
	proof.Keys, err = tree.Edit(ctx, fetch, kc, base.Keys.Native(), keyEdits)
	if err != nil {
		return proof, err
	}
	proof.URLs, err = tree.Edit(ctx, fetch, kc, base.URLs.Native(), urls)
	if err != nil {
		return proof, err
	}
	if !sameJSON(state.Root(proof.Docs.Root), p.Pointer.Docs) || !sameJSON(state.Root(proof.Keys.Root), p.Pointer.Keys) || !sameJSON(state.Root(proof.URLs.Root), p.Pointer.URLs) {
		return proof, invalid("candidate private roots differ from independent contributions")
	}
	return proof, nil
}

func privateTree(role format.Role) tree.Collection {
	return tree.Collection{Role: role, Context: format.Context{Private: true}}
}
func privateValue(ctx context.Context, fetch tree.Fetch, c tree.Collection, root format.Root, key format.Key) (any, bool, error) {
	item, found, err := tree.Lookup(ctx, fetch, c, root, key)
	if err != nil || !found {
		return nil, found, err
	}
	value, err := c.Value(item)
	return value, true, err
}
func sameJSON(a, b any) bool {
	x, err := json.Marshal(a)
	if err != nil {
		return false
	}
	y, err := json.Marshal(b)
	return err == nil && bytes.Equal(x, y)
}

func expectedURLs(ctx context.Context, fetch tree.Fetch, root format.Root, changes []verifiedChange) ([]tree.Mutation, error) {
	c := privateTree(format.RoleKeys)
	vacated, claims := map[string]uint32{}, map[string]uint32{}
	targets := map[string]bool{}
	for _, change := range changes {
		if old := change.Before; old != nil {
			if id, exists := vacated[old.URL]; exists && id != old.DocID {
				return nil, invalid("published documents share URL")
			}
			vacated[old.URL] = old.DocID
			targets[old.URL] = true
		}
		if next := change.After; next != nil {
			if id, exists := claims[next.URL]; exists && id != next.DocID {
				return nil, invalid("candidate documents share URL")
			}
			claims[next.URL] = next.DocID
			targets[next.URL] = true
		}
	}
	names := make([]string, 0, len(targets))
	for name := range targets {
		names = append(names, name)
	}
	slices.Sort(names)
	mutations := []tree.Mutation{}
	for _, url := range names {
		value, found, err := privateValue(ctx, fetch, c, root, format.TextKey(url))
		if err != nil {
			return nil, err
		}
		var prior uint32
		if found {
			prior = value.(format.KeyRow).DocID
		}
		released, replacing := vacated[url]
		if replacing && (!found || released != prior) {
			return nil, invalid("published URL owner differs from document")
		}
		next, claimed := claims[url]
		if claimed && found && !replacing && prior != next {
			return nil, invalid("candidate claims an unchanged holder URL")
		}
		if claimed && found && prior == next {
			continue
		}
		mutation := tree.Mutation{Key: format.TextKey(url)}
		if claimed {
			item, err := c.Item(format.KeyRow{SourceKey: url, DocID: next})
			if err != nil {
				return nil, err
			}
			mutation.Item = &item
		}
		mutations = append(mutations, mutation)
	}
	return mutations, nil
}
