package querydriver

import (
	"fmt"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

// Synthetic checker inputs are separate from the durable native fixtures.
func goodFieldPrepareReuseObservation(mode string) fieldPrepareReuseObservation {
	object := func(s string, kind format.Kind) tree.Object {
		return tree.Object{Descriptor: format.Descriptor{Kind: kind, Digest: format.Digest(strings.Repeat(s, 64))}, Stored: []byte(s)}
	}
	kind := format.KindPostingChunk
	reused := map[string]int{"heron": 2, "marsh": 2}
	if mode == "lexical" {
		kind = format.KindTermLeaf
		reused = map[string]int{"body": 2}
	}
	old, newObject, a, b := object("a", kind), object("b", kind), object("c", kind), object("d", kind)
	manifest := object("e", format.KindManifest)
	o := fieldPrepareReuseObservation{mode: mode, parent: []tree.Object{old, a, b}, full: []tree.Object{newObject, a, b, manifest}, installed: []tree.Object{newObject, manifest}, overlay: []tree.Object{newObject, a, b, manifest}, released: []format.Descriptor{old.Descriptor}, candidateManifest: manifest, fullManifest: manifest, beforeRoot: []byte("root"), afterRoot: []byte("root"), beforeInput: []byte("input"), afterInput: []byte("input"), beforeHost: map[string][]byte{"head": []byte("head")}, afterHost: map[string][]byte{"head": []byte("head")}, beforeObjects: map[string][]byte{"old": []byte("old")}, afterObjects: map[string][]byte{"old": []byte("old")}, beforeHolders: []format.DocRecord{{DocID: 1, SourceKey: "b", Fingerprint: "stable"}}, afterHolders: []format.DocRecord{{DocID: 1, SourceKey: "b", Fingerprint: "stable"}}, postings: map[string][]format.Posting{}, reused: reused, leaves: 3, analysed: 1}
	for _, key := range []string{"heron", "marsh"} {
		count := 4096
		if mode == "lexical" {
			count = 1
		}
		for i := 0; i < count; i++ {
			pos := uint32(0)
			if key == "marsh" {
				pos = 1
			}
			if i == 0 {
				pos = 1 - pos
			}
			o.postings[key] = append(o.postings[key], format.Posting{DocDelta: uint32(i), WordCount: 2, Surfaces: []string{key}, Runs: []format.Run{{Weight: 24, Positions: []uint32{pos}}}})
		}
	}
	if mode == "lexical" {
		for i := 0; i < 8192; i++ {
			word := fieldPrepareReuseWord(i)
			o.postings[word] = []format.Posting{{DocDelta: 1, WordCount: 8192, Surfaces: []string{word}, Runs: []format.Run{{Weight: 24, Positions: []uint32{uint32(i)}}}}}
		}
	}
	return o
}

func fieldPrepareReuseWord(i int) string {
	s := "kingzz"
	for j := 0; j < 4; j++ {
		s += string(byte('a' + i%26))
		i /= 26
	}
	return s + "q"
}

func TestFieldPrepareReuseReviewedMismatches(t *testing.T) {
	for _, mode := range []string{"posting", "lexical"} {
		t.Run(mode, func(t *testing.T) {
			baseline := goodFieldPrepareReuseObservation(mode)
			if err := checkFieldPrepareReuse(baseline); err != nil {
				t.Fatalf("valid: %v", err)
			}
			for _, fault := range []string{"manifest", "manifest-bytes", "missing-install", "extra-install", "install-bytes", "missing-release", "live-release", "duplicate-install", "duplicate-release", "overlay", "root", "host", "input", "parent", "holder", "analysed", "reuse", "leaves", "membership", "word-count", "surface", "position", "weight", "missing-term", "extra-term"} {
				t.Run(fault, func(t *testing.T) {
					o := goodFieldPrepareReuseObservation(mode)
					switch fault {
					case "manifest":
						o.candidateManifest.Descriptor.Digest = format.Digest(strings.Repeat("f", 64))
					case "manifest-bytes":
						o.candidateManifest.Stored = []byte("wrong")
					case "missing-install":
						o.installed = o.installed[1:]
					case "extra-install":
						o.installed = append(o.installed, o.full[1])
					case "install-bytes":
						o.installed[0].Stored = []byte("wrong")
					case "missing-release":
						o.released = nil
					case "live-release":
						o.released = append(o.released, o.full[1].Descriptor)
					case "duplicate-install":
						o.installed = append(o.installed, o.installed[0])
					case "duplicate-release":
						o.released = append(o.released, o.released[0])
					case "overlay":
						o.overlay = o.overlay[1:]
					case "root":
						o.afterRoot = []byte("changed")
					case "host":
						o.afterHost["head"] = []byte("changed")
					case "input":
						o.afterInput = []byte("changed")
					case "parent":
						o.afterObjects["old"] = []byte("changed")
					case "holder":
						o.afterHolders[0].Fingerprint = "changed"
					case "analysed":
						o.analysed = 2
					case "reuse":
						for key := range o.reused {
							o.reused[key] = 0
						}
					case "leaves":
						o.leaves = 0
					case "membership":
						o.postings["heron"] = nil
					case "word-count":
						o.postings["heron"][0].WordCount++
					case "surface":
						o.postings["heron"][0].Surfaces[0] = "wrong"
					case "position":
						o.postings["heron"][0].Runs[0].Positions[0]++
					case "weight":
						o.postings["heron"][0].Runs[0].Weight = 48
					case "missing-term":
						delete(o.postings, "marsh")
					case "extra-term":
						o.postings["extra"] = o.postings["marsh"]
					}
					id := "A-SC029-050"
					if mode == "lexical" {
						id = "A-SC029-051"
					}
					if err := checkFieldPrepareReuse(o); err == nil || !strings.Contains(err.Error(), id) {
						t.Fatalf("accepted %s/%s: %v", mode, fault, err)
					}
				})
			}
		})
	}
}

func TestFieldPrepareReuseIndependentWords(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 8192; i++ {
		s := fieldPrepareReuseWord(i)
		if seen[s] || len(s) != 11 {
			t.Fatal(fmt.Sprint(i, s))
		}
		seen[s] = true
	}
}
