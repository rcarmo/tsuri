package tree

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func TestSC070IndependentCuts(t *testing.T) {
	var fixture struct {
		Schema string
		Cases  []struct {
			Role          format.Role
			Level         uint8
			Keys          []json.RawMessage
			Sizes, Hashes []uint32
			Cuts          []int
		}
	}
	b, e := os.ReadFile("../../../testdata/fixtures/tree-cdc.json")
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, &fixture); e != nil {
		t.Fatal(e)
	}
	if fixture.Schema != "tsuri-cdc-2" || len(fixture.Cases) != 20 {
		t.Fatal("bad fixture")
	}
	for _, g := range fixture.Cases {
		t.Run(fmt.Sprintf("role%d/level%d", g.Role, g.Level), func(t *testing.T) {
			points := make([]Point, len(g.Keys))
			for i, raw := range g.Keys {
				var k format.Key
				switch g.Role {
				case format.RoleTerms, format.RoleFilters, format.RoleKeys:
					var s string
					_ = json.Unmarshal(raw, &s)
					k = format.TextKey(s)
				case format.RoleIntervals:
					var s string
					_ = json.Unmarshal(raw, &s)
					k = format.DigestKey(format.Digest(s))
				default:
					var n uint32
					_ = json.Unmarshal(raw, &n)
					k = format.IDKey(n)
				}
				points[i] = Point{Key: k, Size: g.Sizes[i]}
				h, e := Hash(g.Role, g.Level, k)
				if e != nil || h != g.Hashes[i] {
					t.Fatalf("hash %d got %d %v want %d", i, h, e, g.Hashes[i])
				}
			}
			cuts, e := Cuts(g.Role, g.Level, points)
			if e != nil || !reflect.DeepEqual(cuts, g.Cuts) {
				t.Fatalf("cuts got %v %v want %v", cuts, e, g.Cuts)
			}
		})
	}
}
func TestSC070ChunkEdges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		role   format.Role
		level  uint8
		points []Point
		want   []int
		code   format.Code
	}{
		{"empty", format.RoleKeys, 0, nil, nil, ""},
		{"oversized item", format.RoleKeys, 0, []Point{{format.TextKey("a"), 100000}, {format.TextKey("b"), 1}}, []int{1, 2}, ""},
		{"max lookahead", format.RoleKeys, 0, []Point{{format.TextKey("a"), 18000}, {format.TextKey("b"), 18000}}, []int{1, 2}, ""},
		{"zero size", format.RoleKeys, 0, []Point{{format.TextKey("a"), 0}}, nil, format.CodeInvalid},
		{"duplicate", format.RoleKeys, 0, []Point{{format.TextKey("a"), 1}, {format.TextKey("a"), 1}}, nil, format.CodeDuplicate},
		{"unordered", format.RoleKeys, 0, []Point{{format.TextKey("z"), 1}, {format.TextKey("a"), 1}}, nil, format.CodeOrder},
		{"role", 99, 0, nil, nil, format.CodeInvalid},
		{"level", format.RoleKeys, 8, nil, nil, format.CodeInvalid},
		{"key type", format.RoleKeys, 0, []Point{{format.IDKey(1), 1}}, nil, format.CodeInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, e := Cuts(tc.role, tc.level, tc.points)
			if format.CodeOf(e) != tc.code || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v %v expected %v %s", got, e, tc.want, tc.code)
			}
		})
	}
}
