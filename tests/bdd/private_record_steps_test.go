//go:build bdd

package bdd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

type privateRecordFixture struct {
	store         state.RecordStore
	parent, child string
	size          int
	changes       []state.RecordChange
	cost          state.RecordCost
}

func initializePrivateRecordSteps(sc *godog.ScenarioContext) {
	sc.Step(`^the interactive record preview fixture verifies bootstrap fields links and load more$`, func() error {
		cmd := exec.Command("go", "test", "-tags", "bdd", "./tests/bdd", "-count=1", "-v", "-run", "^TestFieldDemoBrowser$")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC059-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the field demo browser fixture verifies local fields phrase isolation filters sorts and paging$`, func() error {
		cmd := exec.Command("go", "test", "-tags", "bdd", "./tests/bdd", "-count=1", "-v", "-run", "^TestFieldDemoBrowser$")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC058-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the staged CLI field fixture verifies preparation publication and metadata search$`, func() error {
		cmd := exec.Command("go", "test", "./cmd/tsuri", "-count=1", "-run", "^TestPrepareCLIFields$")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC057-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the record audit fixture rejects forged noops manifest drift and extraneous paths$`, func() error {
		cmd := exec.Command("go", "test", "./build", "./publish", "-count=1", "-run", "^TestRecordGenerationRejectsInconsistentPrior$|^TestRecordPublicationRejects")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC056-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the CLI field output fixture verifies body title and selected metadata displays$`, func() error {
		cmd := exec.Command("go", "test", "./cmd/tsuri", "-count=1", "-run", "^TestRecordSearchCLIFields$")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC055-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the registry delta fixture verifies retained profiles and removed declarations$`, func() error {
		cmd := exec.Command("go", "test", "./build", "./publish", "-count=1", "-run", "^TestRecordRegistryDelta$|^TestRecordRegistryPublicationSequence$")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC054-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the record publication fixture verifies generation search no-op conflicts and recovery$`, func() error {
		cmd := exec.Command("go", "test", "./publish", "./cmd/tsuri", "-count=1", "-run", "TestRecordGenerationPublication|TestRecordPublicationFailureBeforeHead|TestRecordUpdateCLI")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC053-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the record filter fixture verifies native facets filters and sorted search$`, func() error {
		cmd := exec.Command("go", "test", "./build", "-count=1", "-run", "TestRecordFilters|TestRecordSorts")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC052-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the record sort fixture verifies sparse values type conflicts and removal$`, func() error {
		cmd := exec.Command("go", "test", "./build", "-count=1", "-run", "^TestRecordSorts")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC051-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the result column fixture verifies native search excerpts and language moves$`, func() error {
		cmd := exec.Command("go", "test", "./build", "-count=1", "-run", "TestRecordColumns|TestRecordStats")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC050-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the compressed lexical fixture verifies long-key deltas and native search parity$`, func() error {
		cmd := exec.Command("go", "test", "./index", "./build", "-count=1", "-run", "TestLexicalDirectoryDelta|TestRecordLexical")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC049-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the lexical delta fixture verifies prefix keys and canonical path-local roots$`, func() error {
		cmd := exec.Command("go", "test", "./index", "./build", "-count=1", "-run", "TestLexicalDirectoryDelta|TestRecordLexical")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC048-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the field statistics fixture verifies exact totals and bucket-local lengths$`, func() error {
		cmd := exec.Command("go", "test", "./build", "-count=1", "-run", "^TestRecordStats")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC047-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the numeric directory fixture verifies path-local changes and exact roots$`, func() error {
		cmd := exec.Command("go", "test", "./index", "./build", "-count=1", "-run", "TestNumericDirectoryDelta|TestRecordWrappers")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC046-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the bucket posting fixture verifies bounded member reads and unchanged bucket reuse$`, func() error {
		cmd := exec.Command("go", "test", "./build", "./state", "-count=1", "-run", "TestRecordBuckets|TestMembersRange")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC045-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the routed term fixture verifies exact postings block reuse and obsolete term removal$`, func() error {
		cmd := exec.Command("go", "test", "./build", "-count=1", "-run", "^TestRecordTerms")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC044-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the analysed document adapter fixture verifies lazy changed analysis and routed postings$`, func() error {
		cmd := exec.Command("go", "test", "./build", "-count=1", "-run", "^TestRecordDocuments")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC043-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the persistent document fixture verifies stable IDs and exact delta memberships$`, func() error {
		cmd := exec.Command("go", "test", "./state", "-count=1", "-run", "^TestDocumentRecords")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC042-001 %v\n%s", err, out)
		}
		return nil
	})
	sc.Step(`^the verified private delta fixture checks bounded admission and trust failures$`, func() error {
		cmd := exec.Command("go", "test", "./state", "-count=1", "-run", "^TestRecordDelta")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC041-001 %v\n%s", err, out)
		}
		return nil
	})
	var fixtures []privateRecordFixture
	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		for _, f := range fixtures {
			_ = os.RemoveAll(f.store.Dir)
		}
		return ctx, nil
	})
	sc.Step(`^private record trees containing 1000 and 10000 documents$`, func() error {
		for _, size := range []int{1000, 10000} {
			dir, err := os.MkdirTemp(os.TempDir(), "private-records-")
			if err != nil {
				return err
			}
			f := privateRecordFixture{store: state.RecordStore{Dir: dir}}
			fixtures = append(fixtures, f)
			p := &fixtures[len(fixtures)-1]
			p.size = size
			for i := 0; i < size; i++ {
				p.changes = append(p.changes, state.RecordChange{Key: fmt.Sprintf("doc/%08d", i), Value: []byte(fmt.Sprintf("value-%d", i))})
			}
			p.parent, _, err = p.store.Apply(context.Background(), "", p.changes)
			if err != nil {
				return err
			}
		}
		return nil
	})
	sc.Step(`^I replace one document record$`, func() error {
		for i := range fixtures {
			f := &fixtures[i]
			var err error
			f.child, f.cost, err = f.store.Apply(context.Background(), f.parent, []state.RecordChange{{Key: "doc/00000007", Value: []byte("replacement")}})
			if err != nil {
				return err
			}
		}
		return nil
	})
	sc.Step(`^at most 100 tree nodes are read and written for either corpus$`, func() error {
		for _, f := range fixtures {
			fmt.Printf("SC-040 one-record edit: corpus=%d nodes_read=%d nodes_written=%d\n", f.size, f.cost.NodesRead, f.cost.NodesWritten)
			if f.cost.NodesRead > 100 || f.cost.NodesWritten > 100 || f.child == f.parent {
				return fmt.Errorf("A-SC040-001 cost %+v", f.cost)
			}
		}
		return nil
	})
	sc.Step(`^the old root still returns the old owned record$`, func() error {
		for _, f := range fixtures {
			b, _, err := f.store.Get(context.Background(), f.parent, "doc/00000007")
			if err != nil || string(b) != "value-7" {
				return fmt.Errorf("A-SC040-002 parent %q %v", b, err)
			}
			b[0] = 'X'
			b, _, err = f.store.Get(context.Background(), f.parent, "doc/00000007")
			if err != nil || string(b) != "value-7" {
				return fmt.Errorf("A-SC040-002 ownership")
			}
		}
		return nil
	})
	sc.Step(`^an unchanged replacement retains the root and writes no nodes$`, func() error {
		for _, f := range fixtures {
			r, c, err := f.store.Apply(context.Background(), f.child, []state.RecordChange{{Key: "doc/00000007", Value: []byte("replacement")}})
			if err != nil || r != f.child || c.NodesWritten != 0 {
				return fmt.Errorf("A-SC040-003 no-op %+v %v", c, err)
			}
		}
		return nil
	})
	sc.Step(`^a deletion removes only its key$`, func() error {
		for _, f := range fixtures {
			r, _, err := f.store.Apply(context.Background(), f.child, []state.RecordChange{{Key: "doc/00000007", Delete: true}})
			if err != nil {
				return err
			}
			changes := append([]state.RecordChange(nil), f.changes[:7]...)
			changes = append(changes, f.changes[8:]...)
			expected, _, err := f.store.Apply(context.Background(), "", changes)
			if err != nil || r != expected {
				return fmt.Errorf("A-SC040-004 deletion %v", err)
			}
		}
		return nil
	})
	sc.Step(`^rebuilding the same records produces the same root$`, func() error {
		for _, f := range fixtures {
			f.changes[7].Value = []byte("replacement")
			r, _, err := f.store.Apply(context.Background(), "", f.changes)
			if err != nil || r != f.child {
				return fmt.Errorf("A-SC040-005 canonical root %v", err)
			}
		}
		return nil
	})
	// Atomic failure cases live in the native fixture; this scenario executes it
	// once rather than rephrasing assertion-free Given/Then steps.
	sc.Step(`^the private root handoff fixture verifies stale parents cancellation corruption and reopening$`, func() error {
		cmd := exec.Command("go", "test", "./state", "-count=1", "-run", "^TestRecordTreeAtomicHead$")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC040-006 %v\n%s", err, out)
		}
		return nil
	})
}
