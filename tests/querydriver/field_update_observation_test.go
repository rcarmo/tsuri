package querydriver

import (
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func goodFieldUpdateObservation(mode string) fieldUpdateObservation {
	d := format.Descriptor{Digest: format.Digest(strings.Repeat("a", 64))}
	return fieldUpdateObservation{mode: mode, beforeRoot: []byte("root"), afterRoot: []byte("root"), beforeHost: map[string][]byte{"head.json": []byte("head")}, afterHost: map[string][]byte{"head.json": []byte("head")}, beforeInput: []byte("input"), afterInput: []byte("input"), beforePT: format.Profile{Name: "pt", Documents: 1}, afterPT: format.Profile{Name: "pt", Documents: 1}, beforeBody: []format.Term{}, afterBody: []format.Term{}, fullManifest: d, candidateManifest: d, fullBytes: []byte("manifest"), candidateBytes: []byte("manifest"), beforeHolders: []format.DocRecord{{DocID: 1, SourceKey: "b", Fingerprint: d.Digest}}, afterHolders: []format.DocRecord{{DocID: 1, SourceKey: "b", Fingerprint: d.Digest}}, stats: format.Root{Role: format.RoleStats}, expectedStats: format.Root{Role: format.RoleStats}, rows: []format.StatRow{{DocDelta: 0, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 2}}}, {DocDelta: 1, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 1}}}, {DocDelta: 2, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 1}}}}, documentsAnalysed: 1}
}

func TestFieldUpdateReviewedMismatches(t *testing.T) {
	for _, mode := range []string{"profile", "title", "body", "stats"} {
		for _, fault := range []string{"parent", "host", "input", "analysis", "full-descriptor", "full-bytes", "holder", "locality"} {
			t.Run(mode+"/"+fault, func(t *testing.T) {
				o := goodFieldUpdateObservation(mode)
				if err := checkFieldUpdate(o); err != nil {
					t.Fatalf("valid: %v", err)
				}
				switch fault {
				case "parent":
					o.afterRoot = []byte("changed")
				case "host":
					o.afterHost["head.json"] = []byte("changed")
				case "input":
					o.afterInput = []byte("changed")
				case "analysis":
					o.documentsAnalysed = 2
				case "full-descriptor":
					o.candidateManifest.Digest = format.Digest(strings.Repeat("b", 64))
				case "full-bytes":
					o.candidateBytes = []byte("changed")
				case "holder":
					o.afterHolders[0].Fingerprint = format.Digest(strings.Repeat("b", 64))
				case "locality":
					switch mode {
					case "profile":
						o.afterPT.Documents = 2
					case "title":
						o.afterHolders[0].DocID = 2
					case "body":
						o.bodyInstalls = 1
					case "stats":
						o.rows[1].Fields[1].Words = 2
					}
				}
				if err := checkFieldUpdate(o); err == nil || !strings.Contains(err.Error(), "A-SC029-") {
					t.Fatalf("accepted %s/%s: %v", mode, fault, err)
				}
			})
		}
	}
	for _, fault := range []string{"body-root", "stats-root", "stats-membership"} {
		t.Run(fault, func(t *testing.T) {
			mode := "stats"
			if fault == "body-root" {
				mode = "body"
			}
			o := goodFieldUpdateObservation(mode)
			if fault == "body-root" {
				o.afterBody = append(o.afterBody, format.Term{Key: "heron", Field: "body"})
			} else if fault == "stats-root" {
				o.stats.Level = 1
			} else {
				o.rows = o.rows[:2]
			}
			if err := checkFieldUpdate(o); err == nil {
				t.Fatalf("accepted %s", fault)
			}
		})
	}
}
