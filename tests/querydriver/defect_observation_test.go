package querydriver

import (
	"errors"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"strings"
	"testing"
)

func defectObservationFixture() defectObservation {
	d := format.Descriptor{Kind: format.KindFragment, Digest: format.Digest(strings.Repeat("a", 64)), StoredSize: 4, DecodedSize: 8}
	e := &search.Error{Path: d.Path(), Code: format.CodeInvalidSpan, Err: errors.New("invalid span")}
	return defectObservation{descriptor: d, expected: format.CodeInvalidSpan, err: e, stage: "data", response: search.Response{Total: 2, Results: []search.Result{{DocID: 3}, {DocID: 7}}}, data: []search.Result{{DocID: 3}, {}}, fragments: []*format.Fragment{{DocID: 3}, nil}, dataErrors: []error{nil, e}, before: 1, after: 2}
}
func TestDefectGoldenContracts(t *testing.T) {
	for _, name := range []string{"unsupported format major", "incorrect digest", "truncated encoded object", "integer overflow", "invalid text span", "duplicate document ID", "excessive decoded size"} {
		t.Run(name, func(t *testing.T) {
			w := &defectWorld{root: "../.."}
			for _, step := range []func() error{func() error { return w.given(name) }, w.load, w.typedFailure, w.noPartialResult, w.notRetained} {
				if e := step(); e != nil {
					t.Fatal(e)
				}
			}
		})
	}
}

func TestDefectReviewedMismatches(t *testing.T) {
	cases := []struct {
		name, id      string
		check         func(defectObservation) error
		valid, mutate func(*defectObservation)
	}{
		{"missing-error", "A-SC005-001", checkDefectFailure, nil, func(o *defectObservation) { o.err = nil }},
		{"untyped-error", "A-SC005-001", checkDefectFailure, nil, func(o *defectObservation) { o.err = errors.New("invalid span") }},
		{"eager-fragment-load", "A-SC005-001", checkDefectFailure, nil, func(o *defectObservation) { o.stage = "query" }},
		{"late-member-load", "A-SC005-001", checkDefectFailure, func(o *defectObservation) {
			o.descriptor.Kind = format.KindMemberChunk
			o.stage = "query"
			o.err = &search.Error{Path: o.descriptor.Path(), Code: o.expected}
		}, func(o *defectObservation) { o.stage = "data" }},
		{"wrong-code", "A-SC005-001", checkDefectFailure, nil, func(o *defectObservation) { o.expected = format.CodeDigest }},
		{"wrong-path", "A-SC005-001", checkDefectFailure, nil, func(o *defectObservation) { o.err = &search.Error{Path: "other", Code: o.expected} }},
		{"partial-response", "A-SC005-002", checkDefectPartial, func(o *defectObservation) { o.stage = "query"; o.response = search.Response{} }, func(o *defectObservation) { o.response.Total = 1 }},
		{"failed-fragment", "A-SC005-002", checkDefectPartial, nil, func(o *defectObservation) { o.fragments[1] = &format.Fragment{DocID: 7} }},
		{"failed-resolved-result", "A-SC005-002", checkDefectPartial, nil, func(o *defectObservation) { o.data[1].DocID = 7 }},
		{"unaffected-holder", "A-SC005-002", checkDefectPartial, nil, func(o *defectObservation) { o.fragments[0].DocID = 7 }},
		{"missing-data-failure", "A-SC005-002", checkDefectPartial, nil, func(o *defectObservation) { o.dataErrors[1] = nil }},
		{"cached-defect", "A-SC005-003", checkDefectRetry, nil, func(o *defectObservation) { o.after = o.before }},
		{"retry-code", "A-SC005-003", checkDefectRetry, nil, func(o *defectObservation) { o.expected = format.CodeDigest }},
		{"pending-object", "A-SC005-003", checkDefectRetry, nil, func(o *defectObservation) { o.pending.PendingObjects = 1 }},
		{"pending-bytes", "A-SC005-003", checkDefectRetry, nil, func(o *defectObservation) { o.pending.PendingBytes = 1 }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			o := defectObservationFixture()
			if tt.valid != nil {
				tt.valid(&o)
			}
			if e := tt.check(o); e != nil {
				t.Fatal("valid observation:", e)
			}
			tt.mutate(&o)
			if e := tt.check(o); e == nil || !strings.Contains(e.Error(), tt.id) {
				t.Fatalf("mismatch accepted or unnamed: %v", e)
			}
		})
	}
}
