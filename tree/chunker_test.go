package tree

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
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
	b, e := os.ReadFile("../testdata/fixtures/tree-cdc.json")
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, &fixture); e != nil {
		t.Fatal(e)
	}
	if fixture.Schema != "tsuri-cdc-3" || len(fixture.Cases) != 12 {
		t.Fatal("bad fixture")
	}
	for _, g := range fixture.Cases {
		t.Run(fmt.Sprintf("role%d/level%d", g.Role, g.Level), func(t *testing.T) {
			points := make([]Point, len(g.Keys))
			for i, raw := range g.Keys {
				var k format.Key
				switch g.Role {
				case format.RoleTerms, format.RoleFilters:
					var s string
					_ = json.Unmarshal(raw, &s)
					k = format.TextKey(s)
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
			bounds, e := Parameters(g.Role, g.Level)
			if e != nil {
				t.Fatal(e)
			}
			boundaries := make(map[int]bool, len(g.Cuts))
			for _, end := range g.Cuts {
				boundaries[end] = true
			}
			audit := cutAudit{bounds: bounds, role: g.Role, level: g.Level}
			for i, point := range points {
				if e = audit.push(point, boundaries[i+1]); e != nil {
					t.Fatalf("independent audit point %d: %v", i, e)
				}
			}
			if !audit.pending || !audit.boundary {
				t.Fatal("independent audit lacks final boundary")
			}
		})
	}
}

func TestSC070ChunkerEdges(t *testing.T) {
	for _, tc := range []struct {
		name  string
		role  format.Role
		level uint8
		items []Point
		cuts  []int
		code  format.Code
	}{
		{"empty", format.RoleFilters, 0, nil, nil, ""},
		{"oversized item", format.RoleFilters, 0, []Point{{format.TextKey("tag\x00a"), 300000}, {format.TextKey("tag\x00b"), 1}}, []int{1, 2}, ""},
		{"max lookahead", format.RoleFilters, 0, []Point{{format.TextKey("tag\x00a"), 140000}, {format.TextKey("tag\x00b"), 140000}}, []int{1, 2}, ""},
		{"zero size", format.RoleFilters, 0, []Point{{format.TextKey("tag\x00a"), 0}}, nil, format.CodeInvalid},
		{"duplicate", format.RoleFilters, 0, []Point{{format.TextKey("tag\x00a"), 1}, {format.TextKey("tag\x00a"), 1}}, nil, format.CodeDuplicate},
		{"unordered", format.RoleFilters, 0, []Point{{format.TextKey("tag\x00z"), 1}, {format.TextKey("tag\x00a"), 1}}, nil, format.CodeOrder},
		{"role", 0, 0, nil, nil, format.CodeInvalid},
		{"level", format.RoleFilters, 8, nil, nil, format.CodeInvalid},
		{"key type", format.RoleFilters, 0, []Point{{format.IDKey(1), 1}}, nil, format.CodeInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cuts, e := Cuts(tc.role, tc.level, tc.items)
			if tc.code != "" {
				if format.CodeOf(e) != tc.code {
					t.Fatalf("got %v want %s", e, tc.code)
				}
				return
			}
			if e != nil || !reflect.DeepEqual(cuts, tc.cuts) {
				t.Fatalf("got %v %v want %v", cuts, e, tc.cuts)
			}
		})
	}
}
