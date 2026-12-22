package tree

import (
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestCheckedReaderChild(t *testing.T) {
	c := Collection{Role: format.RoleSorts, Context: format.Context{Profile: "en", Field: "date"}, SortType: 1}
	item, err := c.Item(format.SortRow{DocDelta: 1, Value: "2026-01-01"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := Build(testContext, c, []Item{item})
	if err != nil {
		t.Fatal(err)
	}
	if err = CheckRoot(c, b.Root); err != nil {
		t.Fatal(err)
	}
	if err = CheckKey(c, format.IDKey(1)); err != nil {
		t.Fatal(err)
	}
	if err = CheckKey(c, format.TextKey("wrong")); format.CodeOf(err) != format.CodeInvalid {
		t.Fatalf("wrong key=%v", err)
	}
	parent := b.Root.Entries[0]
	raw, err := objectSource(b.Objects)(testContext, parent.Child)
	if err != nil {
		t.Fatal(err)
	}
	r, err := format.DecodeRecord(raw, parent.Child, c.Context)
	if err != nil {
		t.Fatal(err)
	}
	if err = CheckChild(c, parent, 0, r); err != nil {
		t.Fatalf("valid child: %v", err)
	}
	for _, mode := range []string{"count", "range", "level", "context", "kind", "sorttype"} {
		t.Run(mode, func(t *testing.T) {
			p, collection, level := parent, c, uint8(0)
			want := format.CodeInvalid
			switch mode {
			case "count":
				p.Count++
			case "range":
				p.High = format.IDKey(2)
			case "level":
				level = 1
			case "context":
				collection.Context.Profile = "pt"
				want = format.CodeAnalyser
			case "kind":
				p.Child.Kind = format.KindMemberChunk
				want = format.CodeKind
			case "sorttype":
				collection.SortType = 0
			}
			if err := CheckChild(collection, p, level, r); format.CodeOf(err) != want {
				t.Fatalf("check=%v want=%s", err, want)
			}
		})
	}
}
