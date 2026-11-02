package tree

import (
	"context"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"github.com/cucumber/godog"
)

func TestVerifyCanonical(t *testing.T) {
	c := keyCollection()
	rows := keyItems(t, 5000)
	built, e := Build(context.Background(), c, rows)
	if e != nil {
		t.Fatal(e)
	}
	count := 0
	err := VerifyCanonical(context.Background(), objectSource(built.Objects), c, built.Root, func(item Item) error {
		if !reflect.DeepEqual(item.Key(), rows[count].Key()) {
			t.Fatal("wrong row")
		}
		count++
		return nil
	})
	if err != nil || count != len(rows) {
		t.Fatal("canonical audit", count, err)
	}
}
func TestVerifyRejectsNoncanonical(t *testing.T) {
	c := keyCollection()
	items := keyItems(t, 12)
	// Two individually valid leaves with correct parent ranges/counts, but a
	// premature split below the minimum chunk size.
	b := builder{ctx: context.Background(), collection: c, objects: map[format.Digest]Object{}}
	entries := []format.Entry{}
	for _, part := range [][]Item{items[:5], items[5:]} {
		r, e := c.leaf(part)
		if e != nil {
			t.Fatal(e)
		}
		d, e := b.emit(r)
		if e != nil {
			t.Fatal(e)
		}
		entry, e := rowSummary(part, d)
		if e != nil {
			t.Fatal(e)
		}
		entries = append(entries, entry)
	}
	root := format.Root{Role: c.Role, Level: 1, Entries: entries}
	if err := VerifyCanonical(context.Background(), objectSource(objectsSorted(b.objects)), c, root, nil); err == nil {
		t.Fatal("accepted premature leaf boundary")
	}
	good, e := Build(context.Background(), c, items)
	if e != nil {
		t.Fatal(e)
	}
	for _, o := range good.Objects {
		b.objects[o.Descriptor.Digest] = o
	}
	node := format.Node{Role: c.Role, Level: 1, Entries: good.Root.Entries}
	d, e := b.emit(node)
	if e != nil {
		t.Fatal(e)
	}
	entry, e := nodeSummary(node.Entries, d)
	if e != nil {
		t.Fatal(e)
	}
	root = format.Root{Role: c.Role, Level: 2, Entries: []format.Entry{entry}}
	if err := VerifyCanonical(context.Background(), objectSource(objectsSorted(b.objects)), c, root, nil); err == nil {
		t.Fatal("accepted unnecessary root level")
	}
}
func TestVerifyScenarios(t *testing.T) {
	suite := godog.TestSuite{Name: "canonical-verify", Options: &godog.Options{Format: "progress", Paths: []string{"specs/verify.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a complete content-defined collection$`, func() {})
		s.Step(`^its closure is audited through the shared contextual reader$`, func() {})
		s.Step(`^the canonical tree is accepted and every row is visited once$`, func() { TestVerifyCanonical(t) })
		s.Step(`^validly encoded premature chunks and unnecessary root levels are rejected$`, func() { TestVerifyRejectsNoncanonical(t) })
	}}
	if suite.Run() != 0 {
		t.Fatal("canonical verify scenario failed")
	}
}
