package tree

import (
	"context"
	"errors"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"github.com/cucumber/godog"
)

func TestDescribeReference(t *testing.T) {
	c := keyCollection()
	built, err := Build(context.Background(), c, keyItems(t, 5000))
	if err != nil {
		t.Fatal(err)
	}
	source := objectSource(built.Objects)
	nodes, leaves := 0, 0
	for _, o := range built.Objects {
		fetches := 0
		fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) { fetches++; return source(ctx, d) }
		entry, level, err := Describe(context.Background(), fetch, c, o.Descriptor)
		if err != nil {
			t.Fatal(err)
		}
		if fetches != 1 {
			t.Fatal("description walked children", fetches)
		}
		if entry.Child != o.Descriptor || entry.Count == 0 {
			t.Fatal("invalid description")
		}
		if level == 0 {
			leaves++
		} else {
			nodes++
		}
		found, err := HasReference(context.Background(), source, c, built.Root, level, entry)
		if err != nil || !found {
			t.Fatal("described reference did not bind to tree", err)
		}
	}
	if nodes == 0 || leaves == 0 {
		t.Fatal("fixture omits nodes or leaves")
	}
	sentinel := errors.New("fetch")
	if _, _, err = Describe(context.Background(), func(context.Context, format.Descriptor) ([]byte, error) { return nil, sentinel }, c, built.Objects[0].Descriptor); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err = Describe(ctx, source, c, built.Objects[0].Descriptor); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	bad := Collection{Role: format.RoleDocs, Context: format.Context{Private: true}}
	if _, _, err = Describe(context.Background(), source, bad, built.Objects[0].Descriptor); err == nil {
		t.Fatal("wrong role accepted")
	}
}
func TestDescribeScenario(t *testing.T) {
	verified := false
	suite := godog.TestSuite{Name: "describe", Options: &godog.Options{Format: "progress", Paths: []string{"specs/describe.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a collection with checked leaves and nodes$`, func() error { verified = false; return nil })
		s.Step(`^each reference is derived from its object bytes$`, func() error { verified = t.Run("reference", TestDescribeReference); return nil })
		s.Step(`^its metadata binds to the tree with one fetch and no child traversal$`, func() error {
			if !verified {
				return errors.New("reference assertion failed")
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("describe scenario failed")
	}
}

func TestDescribeStatisticsWidth(t *testing.T) {
	_, leaf, err := format.Encode(format.StatsLeaf{Profile: "en", Rows: []format.StatRow{{DocDelta: 0, Fields: []format.FieldWords{{Field: 0, Words: 1}, {Field: 1, Words: 1}}}}})
	if err != nil {
		t.Fatal(err)
	}
	raw, d, err := format.Encode(format.Node{Role: format.RoleStats, Level: 1, Entries: []format.Entry{{Low: format.IDKey(0), High: format.IDKey(0), Child: leaf, Count: 1, Aggregate: []uint64{1, 1, 1, 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	fetch := func(context.Context, format.Descriptor) ([]byte, error) { return raw, nil }
	c := Collection{Role: format.RoleStats, Context: format.Context{Profile: "en"}, FieldCount: 3}
	if _, _, err = Describe(context.Background(), fetch, c, d); err == nil {
		t.Fatal("statistics node with wrong field width accepted")
	}
}
