package publish

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

func preparedEnvelope(t testing.TB) (*state.Store, *build.Plan, build.Document, build.Options) {
	t.Helper()
	base := t.TempDir()
	s, e := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"))
	if e != nil {
		t.Fatal(e)
	}
	text, e := analysis.ExtractText("alpha beta", "en", 24)
	if e != nil {
		t.Fatal(e)
	}
	doc := build.Document{SourceKey: "a", URL: "/a", Title: "Title", Extraction: text}
	o := build.Options{Lineage: "publish-envelope", Client: &build.ClientBundle{Entry: "client/0123456789abcdef/tsuri.js", Files: []index.AssetFile{{Path: "client/0123456789abcdef/tsuri.js", Bytes: []byte("export default 1;")}}}}
	p, e := build.Prepare(context.Background(), s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, o)
	if e != nil {
		t.Fatal(e)
	}
	return s, p, doc, o
}
func fixtureCommit(t testing.TB, s *state.Store, p *build.Plan) {
	t.Helper()
	e := s.WithLock(context.Background(), func(tx *state.Locked) error {
		candidate, e := tx.Candidate()
		if e != nil {
			return e
		}
		etag := ""
		if p.Parent != nil {
			etag = "parent"
		}
		j, e := state.NewJournal(p.Parent, *candidate, etag)
		if e != nil {
			return e
		}
		j.Phase = state.PhaseVisible
		if e = tx.WriteJournal(j); e != nil {
			return e
		}
		r := state.Receipt{Lineage: j.Lineage, Revision: j.Revision, ParentManifest: j.ParentManifest, Manifest: j.Manifest.Digest, HeadTag: j.HeadTag, Verified: true, VerifiedAt: "2026-11-02T16:00:00Z"}
		if e = tx.RecordVerified(r); e != nil {
			return e
		}
		return tx.Commit(r)
	})
	if e != nil {
		t.Fatal(e)
	}
}
func objectFiles(t testing.TB, s *state.Store) map[string]string {
	t.Helper()
	out := map[string]string{}
	e := filepath.WalkDir(s.Dir(), func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		out[path] = fmt.Sprintf("%d:%s", info.ModTime().UnixNano(), b)
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return out
}
func envelopeSum(b []byte) format.Digest { return format.Digest(fmt.Sprintf("%x", sha256.Sum256(b))) }
func TestEnvelopeAcceptsPreparedCandidateReadOnly(t *testing.T) {
	s, p, _, _ := preparedEnvelope(t)
	before := objectFiles(t, s)
	e, err := checkEnvelope(context.Background(), s, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.objects) != len(p.Public)+len(p.Private) {
		t.Fatal("envelope omitted an object")
	}
	if len(e.records) != 0 {
		t.Fatal("envelope retained decoded object payloads")
	}
	after := objectFiles(t, s)
	if len(before) != len(after) {
		t.Fatal("validation wrote a file")
	}
	for name, data := range before {
		if after[name] != data {
			t.Fatal("validation changed source")
		}
	}
}
func TestEnvelopeRejectsForgeries(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, c := range []struct {
		name  string
		forge func(*build.Plan)
	}{
		{"lineage", func(p *build.Plan) { p.Pointer.Lineage = "foreign" }},
		{"metadata-cap", func(p *build.Plan) {
			p.Pointer.Config.Metadata = nil
			for i := 0; i < 255; i++ {
				p.Pointer.Config.Metadata = append(p.Pointer.Config.Metadata, fmt.Sprintf("m%03d", i))
			}
		}},
		{"revision", func(p *build.Plan) { p.Pointer.Revision++ }},
		{"head-bytes", func(p *build.Plan) { p.Head = append([]byte(" "), p.Head...); p.Pointer.HeadTag = envelopeSum(p.Head) }},
		{"head-tag", func(p *build.Plan) { p.Pointer.HeadTag = format.Digest(fmt.Sprintf("%064x", 1)) }},
		{"manifest-model", func(p *build.Plan) { p.Manifest.Revision++ }},
		{"manifest-object", func(p *build.Plan) {
			p.ManifestObject.Stored = bytes.Clone(p.ManifestObject.Stored)
			p.ManifestObject.Stored[0] ^= 1
		}},
		{"object-bytes", func(p *build.Plan) { p.Public[0].Stored = bytes.Clone(p.Public[0].Stored); p.Public[0].Stored[0] ^= 1 }},
		{"duplicate-public", func(p *build.Plan) { p.Public = append(p.Public, p.Public[0]) }},
		{"public-private-leaf", func(p *build.Plan) { p.Public = append(p.Public, p.Private[0]); p.Private = p.Private[1:] }},
		{"private-public-leaf", func(p *build.Plan) { p.Private = append(p.Private, p.Public[0]); p.Public = p.Public[1:] }},
		{"private-public-node", func(p *build.Plan) {
			root := p.Pointer.Docs.Native()
			n := format.Node(root)
			n.Level = 1
			stored, d, err := format.Encode(n)
			if err != nil {
				panic(err)
			}
			p.Public = append(p.Public, tree.Object{Descriptor: d, Stored: stored})
		}},
		{"missing-manifest", func(p *build.Plan) {
			for i, o := range p.Public {
				if o.Descriptor.Kind == format.KindManifest {
					p.Public = append(p.Public[:i], p.Public[i+1:]...)
					break
				}
			}
		}},
		{"release-add-overlap", func(p *build.Plan) { p.Released = append(p.Released, p.Public[0].Descriptor) }},
		{"duplicate-release", func(p *build.Plan) { p.Released = []format.Descriptor{p.Public[0].Descriptor, p.Public[0].Descriptor} }},
		{"missing-client", func(p *build.Plan) { p.ClientFiles = nil }},
		{"client-bytes", func(p *build.Plan) { p.ClientFiles[0].Bytes = []byte("forged") }},
		{"client-path", func(p *build.Plan) { p.ClientFiles[0].Path = "../private" }},
		{"unbound-parent", func(p *build.Plan) { p.Parent = &state.Snapshot{Pointer: p.Pointer, Digest: p.Pointer.HeadTag} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, p, _, _ := preparedEnvelope(t)
			c.forge(p)
			if _, err := checkEnvelope(context.Background(), s, p); err == nil {
				t.Fatal("forged envelope accepted")
			}
		})
	}
}
func TestEnvelopeUnchangedHasNoWritableDelta(t *testing.T) {
	for _, bad := range []bool{false, true} {
		t.Run(fmt.Sprint(bad), func(t *testing.T) {
			s, p, doc, o := preparedEnvelope(t)
			fixtureCommit(t, s, p)
			o.Client = nil
			unchanged, err := build.Prepare(context.Background(), s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, o)
			if err != nil {
				t.Fatal(err)
			}
			if !unchanged.Unchanged {
				t.Fatal("fixture is not unchanged")
			}
			if bad {
				unchanged.Public = append(unchanged.Public, p.Public[0])
			}
			_, err = checkEnvelope(context.Background(), s, unchanged)
			if bad && err == nil || !bad && err != nil {
				t.Fatal("unchanged boundary result", err)
			}
		})
	}
}

func TestEnvelopePublishedParentBinding(t *testing.T) {
	for _, c := range []struct {
		name  string
		forge func(*build.Plan)
	}{
		{"valid", func(*build.Plan) {}},
		{"parent-head", func(p *build.Plan) { p.ParentHead = append(p.ParentHead, ' ') }},
		{"parent-manifest", func(p *build.Plan) { p.ParentManifest.Revision++ }},
		{"parent-pointer", func(p *build.Plan) { p.Parent.Pointer.Lineage = "foreign" }},
		{"retention", func(p *build.Plan) { p.Pointer.Retained = nil }},
		{"duplicate-inherited-client", func(p *build.Plan) {
			p.ClientFiles = []index.AssetFile{{Path: p.Manifest.Assets[0].Path, Bytes: []byte("export default 1;")}}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, p, doc, o := preparedEnvelope(t)
			fixtureCommit(t, s, p)
			o.Client = nil
			doc.Title = "updated"
			p, e := build.Prepare(context.Background(), s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, o)
			if e != nil {
				t.Fatal(e)
			}
			c.forge(p)
			_, e = checkEnvelope(context.Background(), s, p)
			if c.name == "valid" && e != nil || c.name != "valid" && e == nil {
				t.Fatal("parent binding result", e)
			}
		})
	}
}
func TestEnvelopeRejectsStaleParent(t *testing.T) {
	s, p, doc, o := preparedEnvelope(t)
	fixtureCommit(t, s, p)
	o.Client = nil
	doc.Title = "next"
	p, e := build.Prepare(context.Background(), s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, o)
	if e != nil {
		t.Fatal(e)
	}
	fixtureCommit(t, s, p)
	if _, e = checkEnvelope(context.Background(), s, p); e == nil {
		t.Fatal("plan following a collected/changed pointer accepted")
	}
}
func TestEnvelopeCancellationAndMissingInputs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := checkEnvelope(ctx, nil, nil); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e := checkEnvelope(context.Background(), nil, nil); state.CodeOf(e) != state.CodeInvalidPlan {
		t.Fatal(e)
	}
}
