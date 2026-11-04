package querydriver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/cucumber/godog"
)

func InitialiseFieldSnapshot(ctx *godog.ScenarioContext) {
	ctx.Step(`^independently read private snapshots and decoded field plans own every mutable component$`, fieldSnapshotOwnership)
	ctx.Step(`^private pointer and preparation handoff JSON preserve exact canonical bytes without stored mutation$`, fieldSnapshotJSON)
}
func fieldSnapshotOwnership() error { return fieldSnapshot("ownership") }
func fieldSnapshotJSON() error      { return fieldSnapshot("json") }

func fieldSnapshotPrepare(s *state.Store, changes build.ChangeSet, client *build.ClientBundle) (*build.Plan, error) {
	return build.Prepare(context.Background(), s, changes, build.Options{Lineage: "field-snapshot", Config: state.Config{Metadata: []string{"description"}}, Client: client})
}

func fieldSnapshotRecord(ctx context.Context, p *build.Plan) (format.DocRecord, error) {
	c := tree.Collection{Role: format.RoleDocs, Context: format.Context{Private: true}}
	item, ok, err := tree.Lookup(ctx, p.Reader(), c, p.Pointer.Docs.Native(), format.IDKey(0))
	if err != nil {
		return format.DocRecord{}, err
	}
	if !ok {
		return format.DocRecord{}, fmt.Errorf("missing snapshot document")
	}
	value, err := c.Value(item)
	if err != nil {
		return format.DocRecord{}, err
	}
	return value.(format.DocRecord), nil
}

func fieldSnapshotMutation(name string, q *build.Plan) error {
	switch name {
	case "config":
		q.Pointer.Config.Metadata[0] = "changed"
		q.Parent.Pointer.Config.Metadata[0] = "changed"
	case "quarantine":
		q.Pointer.IDs.Quarantine[0].Key = "changed"
		q.Parent.Pointer.IDs.Quarantine[0].Key = "changed"
	case "retained":
		for i := range q.Pointer.Retained {
			g := &q.Pointer.Retained[i]
			g.PublishedAt = "changed"
			for _, r := range []*state.Root{&g.Docs, &g.Keys, &g.URLs} {
				if len(r.Entries) == 0 {
					return fmt.Errorf("empty retained root")
				}
				r.Entries[0].Count++
			}
		}
	case "live-roots":
		for _, p := range []*state.Pointer{&q.Pointer, &q.Parent.Pointer} {
			for _, r := range []*state.Root{&p.Docs, &p.Keys, &p.URLs, &p.Intervals} {
				if len(r.Entries) == 0 {
					return fmt.Errorf("empty live root")
				}
				r.Entries[0].Count++
			}
		}
	case "tokens":
		if len(q.Changes.Changes) != 1 || q.Changes.Changes[0].Upsert == nil || len(q.Changes.Changes[0].Upsert.Extraction.Tokens) == 0 {
			return fmt.Errorf("missing extraction token target")
		}
		q.Changes.Changes[0].Upsert.Extraction.Tokens[0].Text = "changed"
	case "anchors":
		if len(q.Changes.Changes[0].Upsert.Extraction.Anchors) == 0 {
			return fmt.Errorf("missing anchor target")
		}
		q.Changes.Changes[0].Upsert.Extraction.Anchors[0].ID = "changed"
	case "metadata":
		f := q.Changes.Changes[0].Upsert.Extraction.Fields
		f.Meta["description"] = "changed"
		f.Filters["tag"][0] = "changed"
		f.Sorts["title"] = analysis.SortValue{Type: "string", Value: "changed"}
	case "client-bytes":
		q.ClientFiles[0].Bytes[0] ^= 1
	case "object-bytes":
		for i := range q.Public {
			q.Public[i].Stored[0] ^= 1
		}
		for i := range q.Private {
			q.Private[i].Stored[0] ^= 1
		}
		q.ManifestObject.Stored[0] ^= 1
		q.Head[0] ^= 1
		q.ParentHead[0] ^= 1
	case "counter-maps":
		q.Counters.ObjectsRead["manifest"] = 999
		q.Counters.ObjectsWritten["fragment"] = 999
	default:
		return fmt.Errorf("unknown snapshot mutation %s", name)
	}
	return nil
}

func fieldSnapshot(mode string) error {
	ctx := context.Background()
	world := &fieldCheckpointWorld{}
	s, err := world.store()
	if err != nil {
		return err
	}
	defer os.RemoveAll(world.tmp)
	rich := func(key string) (build.Document, error) {
		e, err := analysis.ExtractHTML(key, []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh" data-tsuri-filter="tag:bird" data-tsuri-sort="title:Heron"><h2 id="birds">heron</h2> marsh</body></html>`))
		return build.Document{SourceKey: key, URL: "/" + key, Title: "heron title", Extraction: e}, err
	}
	a, err := rich("a")
	if err != nil {
		return err
	}
	b, err := rich("b")
	if err != nil {
		return err
	}
	p, err := fieldSnapshotPrepare(s, build.ChangeSet{Changes: []build.Change{{Upsert: &a}, {Upsert: &b}}}, nil)
	if err != nil {
		return err
	}
	if err = fieldCheckpointPublish(s, p); err != nil {
		return err
	}
	a.Title = "heron second"
	p, err = fieldSnapshotPrepare(s, build.ChangeSet{Changes: []build.Change{{Upsert: &a}, {Remove: "b"}}}, nil)
	if err != nil {
		return err
	}
	if err = fieldCheckpointPublish(s, p); err != nil {
		return err
	}
	a.Title = "heron third"
	p, err = fieldSnapshotPrepare(s, build.ChangeSet{Changes: []build.Change{{Upsert: &a}}}, &build.ClientBundle{Files: []index.AssetFile{{Path: "client/0123456789abcdef/worker.js", Bytes: []byte("snapshot worker")}}})
	if err != nil {
		return err
	}
	if err = publish.CheckPlan(ctx, s, p); err != nil {
		return err
	}
	raw, err := build.EncodePlan(p)
	if err != nil {
		return err
	}
	if bytes.Contains(raw, []byte(`"Stored"`)) || bytes.Contains(raw, []byte(`"source"`)) || bytes.Contains(raw, p.Public[0].Stored) {
		return fmt.Errorf("A-SC029-053 preparation JSON embeds object bytes or runtime handles")
	}
	original, err := json.Marshal(p)
	if err != nil {
		return err
	}
	s, err = state.Open(s.Dir(), s.OutputDir())
	if err != nil {
		return err
	}
	o := fieldSnapshotObservation{mode: mode, beforePlan: original, encodedPlan: bytes.Clone(raw), mutations: map[string]bool{}}
	o.beforeFiles, err = fieldCheckpointFiles(s)
	if err != nil {
		return err
	}
	q, err := build.DecodePlan(ctx, s, raw)
	if err != nil {
		return err
	}
	o.restoredPlan, err = build.EncodePlan(q)
	if err != nil {
		return err
	}
	for i := 0; i < 2; i++ {
		var snap *state.Snapshot
		if i == 0 {
			snap, err = s.Root(ctx)
		} else {
			snap, err = s.Candidate(ctx)
		}
		if err != nil || snap == nil {
			return fmt.Errorf("missing snapshot %d: %v", i, err)
		}
		encoded, e := state.EncodePointer(snap.Pointer)
		if e != nil {
			return e
		}
		disk := o.beforeFiles[[]string{"private/root.json", "private/candidate.json"}[i]]
		sum := sha256.Sum256(disk)
		if !bytes.Equal(encoded, disk) || snap.Digest != format.Digest(fmt.Sprintf("%x", sum)) {
			return fmt.Errorf("A-SC029-053 pointer digest or disk JSON differs")
		}
		before, e := json.Marshal(snap.Pointer)
		if e != nil {
			return e
		}
		decoded, e := state.DecodePointer(encoded, i == 0)
		if e != nil {
			return e
		}
		again, e := state.EncodePointer(decoded)
		if e != nil {
			return e
		}
		after, e := json.Marshal(snap.Pointer)
		if e != nil || !bytes.Equal(before, after) {
			return fmt.Errorf("A-SC029-053 pointer encoding mutated input: %v", e)
		}
		o.pointerBytes = append(o.pointerBytes, encoded)
		o.reencodedPointers = append(o.reencodedPointers, again)
		if i == 0 {
			o.published = decoded
		} else {
			o.candidate = decoded
		}
	}
	if mode == "ownership" {
		for _, name := range []string{"config", "quarantine", "retained", "live-roots", "tokens", "anchors", "metadata", "client-bytes", "object-bytes", "counter-maps"} {
			left, e := build.DecodePlan(ctx, s, raw)
			if e != nil {
				return e
			}
			right, e := build.DecodePlan(ctx, s, raw)
			if e != nil {
				return e
			}
			peerBefore, e := json.Marshal(right)
			if e != nil {
				return e
			}
			leftBefore, e := json.Marshal(left)
			if e != nil {
				return e
			}
			if e = fieldSnapshotMutation(name, left); e != nil {
				return fmt.Errorf("A-SC029-052 %s: %w", name, e)
			}
			peerAfter, e := json.Marshal(right)
			if e != nil {
				return e
			}
			leftAfter, e := json.Marshal(left)
			if e != nil {
				return e
			}
			o.mutations[name] = !bytes.Equal(leftBefore, leftAfter) && bytes.Equal(peerBefore, peerAfter)
		}
		for _, name := range []string{"field-keys", "filters", "sorts"} {
			left, e := fieldSnapshotRecord(ctx, q)
			if e != nil {
				return e
			}
			right, e := fieldSnapshotRecord(ctx, q)
			if e != nil {
				return e
			}
			peerBefore, _ := json.Marshal(right)
			leftBefore, _ := json.Marshal(left)
			switch name {
			case "field-keys":
				if len(left.FieldKeys) != 3 {
					return fmt.Errorf("A-SC029-052 missing three field key targets")
				}
				for i := range left.FieldKeys {
					if len(left.FieldKeys[i].Keys) == 0 {
						return fmt.Errorf("empty field keys")
					}
					left.FieldKeys[i].Keys[0] = "changed"
				}
			case "filters":
				if len(left.Filters) != 1 || len(left.Filters[0].Values) != 1 {
					return fmt.Errorf("A-SC029-052 filter target absent")
				}
				left.Filters[0].Values[0] = "changed"
			case "sorts":
				if len(left.Sorts) != 1 {
					return fmt.Errorf("A-SC029-052 sort target absent")
				}
				left.Sorts[0].Value = "changed"
			}
			peerAfter, _ := json.Marshal(right)
			leftAfter, _ := json.Marshal(left)
			o.mutations[name] = !bytes.Equal(leftBefore, leftAfter) && bytes.Equal(peerBefore, peerAfter)
		}
		// Read-only Store snapshots are independently decoded on each call.
		one, e := s.Root(ctx)
		if e != nil {
			return e
		}
		peer, e := s.Root(ctx)
		if e != nil {
			return e
		}
		peerBefore, _ := json.Marshal(peer)
		one.Pointer.Config.Metadata[0] = "changed"
		one.Pointer.IDs.Quarantine[0].Key = "changed"
		one.Pointer.Retained[0].Docs.Entries[0].Count++
		one.Pointer.Docs.Entries[0].Count++
		peerAfter, _ := json.Marshal(peer)
		if !bytes.Equal(peerBefore, peerAfter) {
			return fmt.Errorf("A-SC029-052 Store.Root aliases snapshots")
		}
		one, e = s.Candidate(ctx)
		if e != nil {
			return e
		}
		peer, e = s.Candidate(ctx)
		if e != nil {
			return e
		}
		peerBefore, _ = json.Marshal(peer)
		one.Pointer.Config.Metadata[0] = "changed"
		one.Pointer.Docs.Entries[0].Count++
		peerAfter, _ = json.Marshal(peer)
		if !bytes.Equal(peerBefore, peerAfter) {
			return fmt.Errorf("A-SC029-052 Store.Candidate aliases snapshots")
		}
	}
	// Overwrite the exact input buffer after decoding; owned plan storage survives.
	copy(raw, bytes.Repeat([]byte("x"), len(raw)))
	again, err := build.EncodePlan(q)
	if err != nil {
		return err
	}
	if !bytes.Equal(again, o.encodedPlan) {
		return fmt.Errorf("A-SC029-052 decoded plan aliases wire bytes")
	}
	for i := 0; i < 2; i++ {
		var fresh *state.Snapshot
		if i == 0 {
			fresh, err = s.Root(ctx)
		} else {
			fresh, err = s.Candidate(ctx)
		}
		if err != nil || fresh == nil {
			return fmt.Errorf("A-SC029-052 fresh snapshot absent: %v", err)
		}
		freshBytes, e := state.EncodePointer(fresh.Pointer)
		sum := sha256.Sum256(o.pointerBytes[i])
		if e != nil || !bytes.Equal(freshBytes, o.pointerBytes[i]) || fresh.Digest != format.Digest(fmt.Sprintf("%x", sum)) {
			return fmt.Errorf("A-SC029-052 fresh pointer or digest differs: %v", e)
		}
	}
	o.afterPlan, err = json.Marshal(p)
	if err != nil {
		return err
	}
	o.afterFiles, err = fieldCheckpointFiles(s)
	if err != nil {
		return err
	}
	return checkFieldSnapshot(o)
}
