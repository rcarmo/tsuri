package build

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
	"github.com/cucumber/godog"
)

func assertPrepareSparseTenThousand(t *testing.T) {
	s := prepareStore(t)
	o := prepareOptions()
	docs := make([]Document, 10000)
	for i := range docs {
		docs[i] = document(t, fmt.Sprintf("doc%05d", i))
	}
	initial := prepareRequired(t, s, upserts(docs...), o)
	commitPrepared(t, s, initial)
	before, err := os.ReadDir(filepath.Join(s.Dir(), "objects"))
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, entry := range before {
		known[entry.Name()] = true
	}
	parent, err := s.Root(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	docs[5013].Title = "A changed title"
	p := prepareRequired(t, s, upserts(docs[5013]), o)
	if p.Counters.DocumentsAnalysed != 1 || p.Counters.DocumentsRead != 1 || p.Counters.ObjectsRead["fragment"] != 0 {
		t.Fatal("sparse edit loaded an unrelated holder or fragment", p.Counters)
	}
	reads := uint64(0)
	for _, n := range p.Counters.ObjectsRead {
		reads += n
	}
	// Each changed closure object permits its old/new route and CDC neighbours;
	// the bound depends on this delta and tree height, not the corpus size.
	height := max(2, parent.Pointer.Docs.Level, parent.Pointer.Keys.Level, parent.Pointer.URLs.Level, parent.Pointer.Intervals.Level)
	workBound := uint64(8*(len(p.Public)+len(p.Private)+len(p.Released)+6)) * uint64(height+1)
	if reads > workBound {
		t.Fatalf("read work %d exceeds delta route bound %d", reads, workBound)
	}
	requirePreparedRoots(t, s, p, docs)
	requireExactPlanDelta(t, p)
	after, err := os.ReadDir(filepath.Join(s.Dir(), "objects"))
	if err != nil {
		t.Fatal(err)
	}
	written := map[string]uint64{}
	var installedBytes uint64
	for _, entry := range after {
		if known[entry.Name()] {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		installedBytes += uint64(info.Size())
		digest := format.Digest(entry.Name()[:64])
		var found bool
		for _, list := range [][]tree.Object{p.Public, p.Private} {
			for _, object := range list {
				if object.Descriptor.Digest == digest {
					role, err := objectRole(object)
					if err != nil {
						t.Fatal(err)
					}
					written[role]++
					found = true
				}
			}
		}
		if !found {
			t.Fatal("installed file is absent from plan")
		}
	}
	if len(written) != len(p.Counters.ObjectsWritten) {
		t.Fatal("write role count differs from installed files")
	}
	for role, n := range written {
		if p.Counters.ObjectsWritten[role] != n {
			t.Fatal("write count differs", role)
		}
	}
	encoded, err := state.EncodePointer(p.Pointer)
	if err != nil {
		t.Fatal(err)
	}
	if p.Counters.PointerBytesWritten != uint64(len(encoded)) || p.Counters.BytesWritten != installedBytes+uint64(len(encoded)) {
		t.Fatal("payload bytes differ from installed files and candidate JSON")
	}
	t.Logf("10k Prepare: analysed=%d loaded=%d source fetches=%d delta=%d+%d releases=%d chunks=%d writes=%v bytes=%d", p.Counters.DocumentsAnalysed, p.Counters.DocumentsRead, reads, len(p.Public), len(p.Private), len(p.Released), p.Counters.ChunksRecut, p.Counters.ObjectsWritten, p.Counters.BytesWritten)
}
func TestPrepareBoundScenarios(t *testing.T) {
	verified := false
	suite := godog.TestSuite{Name: "prepare-bound", Options: &godog.Options{Format: "progress", Paths: []string{"specs/prepare_bound.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a committed ten thousand document generation$`, func() error { verified = false; return nil })
		s.Step(`^one document title is changed$`, func() error {
			verified = t.Run("ten-thousand", assertPrepareSparseTenThousand)
			if !verified {
				return fmt.Errorf("bounded Prepare failed")
			}
			return nil
		})
		done := func() error {
			if !verified {
				return fmt.Errorf("bounded assertion not executed")
			}
			return nil
		}
		s.Step(`^one holder is loaded and analysed without reading a fragment$`, done)
		s.Step(`^the exact public and private delta matches complete builds$`, done)
		s.Step(`^installed payload counts and bytes match the filesystem changes$`, done)
	}}
	if suite.Run() != 0 {
		t.Fatal("bounded Prepare scenario failed")
	}
}
