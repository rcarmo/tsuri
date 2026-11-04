package querydriver

import (
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func goodFieldReuseObservation() fieldReuseObservation {
	descriptor := func(c string) format.Descriptor {
		return format.Descriptor{Kind: format.KindPostingChunk, Digest: format.Digest(strings.Repeat(c, 64))}
	}
	a, b, c := descriptor("a"), descriptor("b"), descriptor("c")
	root := format.Root{Role: format.RoleTerms}
	rows := make([]format.Posting, 4096)
	for i := range rows {
		pos := uint32(0)
		if i == 0 {
			pos = 1
		}
		rows[i] = format.Posting{DocDelta: uint32(i), WordCount: 3, Surfaces: []string{"heron"}, Runs: []format.Run{{Weight: 24, Positions: []uint32{pos}}}}
	}
	return fieldReuseObservation{parent: tree.Result{Root: root, Objects: []tree.Object{{Descriptor: a, Stored: []byte("old")}, {Descriptor: b, Stored: []byte("same1")}, {Descriptor: c, Stored: []byte("same2")}}}, full: tree.Result{Root: root, Objects: []tree.Object{{Descriptor: descriptor("d"), Stored: []byte("new")}, {Descriptor: b, Stored: []byte("same1")}, {Descriptor: c, Stored: []byte("same2")}}}, delta: tree.Result{Root: root, Objects: []tree.Object{{Descriptor: descriptor("d"), Stored: []byte("new")}}, Replaced: []format.Descriptor{a}}, beforeInput: []byte("input"), afterInput: []byte("input"), beforeObjects: map[string][]byte{"a": []byte("old")}, afterObjects: map[string][]byte{"a": []byte("old")}, postings: rows, reused: 2}
}

func TestFieldReuseReviewedMismatches(t *testing.T) {
	for _, fault := range []string{"root", "missing-delta", "extra-delta", "changed-byte", "missing-release", "live-release", "reused-count", "input", "parent", "membership", "word-count", "surface", "position", "weight", "duplicate"} {
		t.Run(fault, func(t *testing.T) {
			o := goodFieldReuseObservation()
			if err := checkFieldReuse(o); err != nil {
				t.Fatalf("valid: %v", err)
			}
			switch fault {
			case "root":
				o.delta.Root.Level = 1
			case "missing-delta":
				o.delta.Objects = nil
			case "extra-delta":
				o.delta.Objects = append(o.delta.Objects, o.full.Objects[1])
			case "changed-byte":
				o.delta.Objects[0].Stored = []byte("wrong")
			case "missing-release":
				o.delta.Replaced = nil
			case "live-release":
				o.delta.Replaced = append(o.delta.Replaced, o.full.Objects[1].Descriptor)
			case "reused-count":
				o.reused = 0
			case "input":
				o.afterInput = []byte("changed")
			case "parent":
				o.afterObjects["a"] = []byte("changed")
			case "membership":
				o.postings = o.postings[:4095]
			case "word-count":
				o.postings[1].WordCount = 4
			case "surface":
				o.postings[1].Surfaces[0] = "wrong"
			case "position":
				o.postings[1].Runs[0].Positions[0] = 1
			case "weight":
				o.postings[1].Runs[0].Weight = 48
			case "duplicate":
				o.delta.Objects = append(o.delta.Objects, o.delta.Objects[0])
			}
			if err := checkFieldReuse(o); err == nil || !strings.Contains(err.Error(), "A-SC029-049") {
				t.Fatalf("accepted %s: %v", fault, err)
			}
		})
	}
}
