package formatdriver

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func reviewedWorld(t *testing.T) *world {
	t.Helper()
	w := &world{root: filepath.Join("..", "..")}
	if err := w.readGoldens("testdata/fixtures/format/cases.json"); err != nil {
		t.Fatal(err)
	}
	if err := w.decodeAll(); err != nil {
		t.Fatal(err)
	}
	return w
}
func TestCodecReviewedMismatches(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		change   func(*world)
		check    func(*world) error
	}{
		{"record scalar", "A-SC025-001", func(w *world) {
			for i := range w.cases {
				if w.cases[i].Name == "fragment" {
					w.cases[i].Record = json.RawMessage(`{"DocID":99}`)
				}
			}
		}, (*world).recordsEqual},
		{"record array", "A-SC025-001", func(w *world) {
			for i := range w.cases {
				if w.cases[i].Name == "fragment" {
					w.cases[i].Record = json.RawMessage(`{"Spans":[]}`)
				}
			}
		}, (*world).recordsEqual},
		{"missing decoded record", "A-SC025-001", func(w *world) { delete(w.got, "fragment") }, (*world).recordsEqual},
		{"kind coverage", "A-SC025-001", func(w *world) {
			for i, c := range w.cases {
				if c.Name == "doc-leaf" {
					w.cases = append(w.cases[:i:i], w.cases[i+1:]...)
					break
				}
			}
		}, (*world).recordsEqual},
		{"CBOR digest", "A-SC025-002", func(w *world) {
			for i := range w.cases {
				if w.cases[i].Name == "fragment" {
					w.cases[i].CBORSHA256 = strings.Repeat("0", 64)
				}
			}
		}, (*world).reencodeAll},
		{"inline provenance", "A-SC025-003", func(w *world) { w.got["flags"].record.(*format.TermLeaf).Terms[0].Body.Postings[0].Runs[1].Flags = 0 }, (*world).flags},
		{"returned defective record", "A-SC025-005", func(w *world) { d := w.got["gzip-crc"]; d.record = w.got["fragment"].record; w.got["gzip-crc"] = d }, (*world).defects},
		{"wrong defective code", "A-SC025-005", func(w *world) {
			d := w.got["gzip-crc"]
			d.err = fmt.Errorf("not the reviewed failure")
			w.got["gzip-crc"] = d
		}, (*world).defects},
		{"missing major failure", "A-SC025-008", func(w *world) { delete(w.got, "major-3") }, (*world).majors},
		{"missing digest-width failure", "A-SC025-010", func(w *world) { delete(w.got, "digest-length-31") }, (*world).digestWidths},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := reviewedWorld(t)
			if err := tc.check(w); err != nil {
				t.Fatalf("baseline: %v", err)
			}
			tc.change(w)
			if err := tc.check(w); err == nil || !strings.Contains(err.Error(), tc.id) {
				t.Fatalf("%s mismatch gave %v, want named %s failure", tc.name, err, tc.id)
			}
		})
	}
}

func TestCodecBoundaryContracts(t *testing.T) {
	w := reviewedWorld(t)
	for _, check := range []struct {
		name string
		run  func() error
	}{
		{"contexts", w.contexts}, {"invalid encode", w.invalidEncode}, {"private public", w.privatePublic},
		{"sequential reuse", w.reuse}, {"concurrent ownership", w.concurrent},
	} {
		t.Run(check.name, func(t *testing.T) {
			if err := check.run(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
