package publishdriver

import (
	"errors"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
)

func protocolFixture() protocolObservation {
	a, b := format.Digest(strings.Repeat("a", 64)), format.Digest(strings.Repeat("b", 64))
	old := &state.Snapshot{Digest: a, Pointer: state.Pointer{Lineage: "fixture", Revision: 1, Manifest: format.Descriptor{Digest: a}, HeadTag: a}}
	next := &state.Snapshot{Digest: b, Pointer: state.Pointer{Lineage: "fixture", Revision: 2, Manifest: format.Descriptor{Digest: b}, HeadTag: b}}
	d := format.Descriptor{Kind: format.KindTermLeaf, Digest: a, StoredSize: 1}
	m := format.Descriptor{Kind: format.KindManifest, Digest: b, StoredSize: 2}
	r := &state.Receipt{Lineage: "fixture", Revision: 2, ParentManifest: a, Manifest: b, HeadTag: b, Verified: true, VerifiedAt: "2026-11-03T20:00:00Z"}
	j := &state.Journal{Phase: state.PhaseVerified, Lineage: "fixture", Revision: 2, Manifest: next.Pointer.Manifest, HeadTag: b, ParentManifest: a, ParentHeadTag: a, ParentPointer: a, CandidatePointer: b, Receipt: *r}
	return protocolObservation{parent: old, root: old, candidate: next, parentHead: []byte("parent"), candidateHead: []byte("candidate"), head: []byte("candidate"), parentETag: "opaque-parent", receipt: r, journal: j, manifest: m, public: []format.Descriptor{d, m}, ops: []string{"put " + d.Path(), "read " + d.Path(), "put " + m.Path(), "read " + m.Path(), "swap opaque-parent", "head"}, urls: []string{"/a.html"}, privateOutside: true, publicOnly: true, privateIntact: true, privateUnchanged: true}
}
func protocolFailure(code state.Code) error { return &state.Error{Code: code} }

func TestProtocolReviewedMismatches(t *testing.T) {
	cases := []struct {
		name, id      string
		valid, mutate func(*protocolObservation)
	}{
		{"failed-upload-head", "A-SC012-001", func(o *protocolObservation) {
			o.err = protocolFailure("upload")
			o.receipt = nil
			o.head = o.parentHead
			o.ops = nil
		}, func(o *protocolObservation) { o.head = o.candidateHead }},
		{"failed-upload-manifest", "A-SC012-001", func(o *protocolObservation) {
			o.err = protocolFailure("upload")
			o.receipt = nil
			o.head = o.parentHead
			o.ops = nil
		}, func(o *protocolObservation) { o.manifestExists = true }},
		{"parent-query", "A-SC012-002", nil, func(o *protocolObservation) { o.urls = nil }},
		{"retryable-journal", "A-SC012-003", func(o *protocolObservation) { o.journal.Phase = state.PhasePrepared }, func(o *protocolObservation) { o.readyErr = protocolFailure(state.CodeBlocked) }},
		{"unpromoted-root", "A-SC012-003", func(o *protocolObservation) { o.journal.Phase = state.PhasePrepared }, func(o *protocolObservation) { o.root = o.candidate }},
		{"dependency-order", "A-SC012-004", nil, func(o *protocolObservation) { o.ops[1], o.ops[2] = o.ops[2], o.ops[1] }},
		{"dependency-missing", "A-SC012-004", nil, func(o *protocolObservation) { o.ops = o.ops[1:] }},
		{"switch-guard", "A-SC012-005", nil, func(o *protocolObservation) { o.ops[4] = "swap foreign" }},
		{"manifest-readback", "A-SC012-005", nil, func(o *protocolObservation) { o.ops[3] = "head" }},
		{"commit-boundary", "A-SC012-005", func(o *protocolObservation) { o.committed = true; o.root = o.candidate; o.journal = nil }, func(o *protocolObservation) { o.root = o.parent }},
		{"applied-retry", "A-SC013-001", nil, func(o *protocolObservation) { o.ops = append(o.ops, "swap opaque-parent") }},
		{"applied-readback", "A-SC013-001", nil, func(o *protocolObservation) { o.ops = o.ops[:5] }},
		{"parent-retry-guard", "A-SC013-002", func(o *protocolObservation) { o.ops = append(o.ops, "swap opaque-parent") }, func(o *protocolObservation) { o.ops[len(o.ops)-1] = "swap other" }},
		{"parent-retry-readback", "A-SC013-002", func(o *protocolObservation) { o.ops = append(o.ops, "swap opaque-parent") }, func(o *protocolObservation) { o.ops[5] = "read other" }},
		{"foreign-overwrite", "A-SC013-003", func(o *protocolObservation) {
			o.err = protocolFailure(state.CodeConflict)
			o.receipt = nil
			o.head = []byte("foreign")
			o.candidateHead = []byte("foreign")
			o.journal.Phase = state.PhaseConflict
			o.prepareErr = protocolFailure(state.CodeBlocked)
		}, func(o *protocolObservation) { o.ops = append(o.ops, "swap foreign") }},
		{"foreign-unblocked", "A-SC013-003", func(o *protocolObservation) {
			o.err = protocolFailure(state.CodeConflict)
			o.receipt = nil
			o.head = []byte("foreign")
			o.candidateHead = []byte("foreign")
			o.journal.Phase = state.PhaseConflict
			o.prepareErr = protocolFailure(state.CodeBlocked)
		}, func(o *protocolObservation) { o.prepareErr = nil }},
		{"dry-receipt", "A-SC013-004", func(o *protocolObservation) {
			o.dryErr = protocolFailure(state.CodeInvalidReceipt)
			o.unverifiedErr = protocolFailure(state.CodeInvalidReceipt)
		}, func(o *protocolObservation) { o.dryErr = nil }},
		{"unverified-receipt", "A-SC013-004", func(o *protocolObservation) {
			o.dryErr = protocolFailure(state.CodeInvalidReceipt)
			o.unverifiedErr = protocolFailure(state.CodeInvalidReceipt)
		}, func(o *protocolObservation) { o.unverifiedErr = nil }},
		{"rejected-receipt-write", "A-SC013-004", func(o *protocolObservation) {
			o.dryErr = protocolFailure(state.CodeInvalidReceipt)
			o.unverifiedErr = protocolFailure(state.CodeInvalidReceipt)
		}, func(o *protocolObservation) { o.privateUnchanged = false }},
		{"visible-journal", "A-SC018-001", func(o *protocolObservation) {
			o.err = errors.Join(protocolFailure("verification"), errProtocolSmoke)
			o.receipt = nil
			o.journal.Phase = state.PhaseVisible
		}, func(o *protocolObservation) { o.journal.ParentPointer = "" }},
		{"smoke-cause", "A-SC018-001", func(o *protocolObservation) {
			o.err = errors.Join(protocolFailure("verification"), errProtocolSmoke)
			o.receipt = nil
			o.journal.Phase = state.PhaseVisible
		}, func(o *protocolObservation) { o.err = protocolFailure("verification") }},
		{"prepare-block", "A-SC018-002", func(o *protocolObservation) {
			o.prepareErr = protocolFailure(state.CodeBlocked)
			o.publishErr = protocolFailure(state.CodeBlocked)
		}, func(o *protocolObservation) { o.prepareErr = nil }},
		{"publish-block", "A-SC018-002", func(o *protocolObservation) {
			o.prepareErr = protocolFailure(state.CodeBlocked)
			o.publishErr = protocolFailure(state.CodeBlocked)
		}, func(o *protocolObservation) { o.publishErr = nil }},
		{"private-object", "A-SC018-003", nil, func(o *protocolObservation) { o.privateIntact = false }},
		{"private-host-leak", "A-SC018-003", nil, func(o *protocolObservation) { o.publicOnly = false }},
		{"recovery-early-promotion", "A-SC018-004", nil, func(o *protocolObservation) { o.root = o.candidate }},
		{"commit-journal", "A-SC018-004", func(o *protocolObservation) { o.committed = true; o.root = o.candidate; o.journal = nil }, func(o *protocolObservation) { o.journal = &state.Journal{Phase: state.PhaseVerified} }},
		{"rollback-immutable-write", "A-SC018-005", func(o *protocolObservation) {
			o.head = o.parentHead
			o.journal = nil
			o.ops = []string{"head", "swap candidate", "head"}
		}, func(o *protocolObservation) { o.ops = append(o.ops, "put objects/forbidden") }},
		{"rollback-root-change", "A-SC018-005", func(o *protocolObservation) {
			o.head = o.parentHead
			o.journal = nil
			o.ops = []string{"head", "swap candidate", "head"}
		}, func(o *protocolObservation) { o.root = o.candidate }},
		{"foreign-rollback", "A-SC018-005", func(o *protocolObservation) {
			o.foreign = true
			o.err = protocolFailure(state.CodeConflict)
			o.ops = []string{"head"}
			o.head = []byte("foreign")
			o.candidateHead = o.head
		}, func(o *protocolObservation) { o.ops = append(o.ops, "swap foreign") }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			o := protocolFixture()
			if tt.valid != nil {
				tt.valid(&o)
			}
			if e := protocolCheck(tt.id, o); e != nil {
				t.Fatal("valid observation:", e)
			}
			tt.mutate(&o)
			e := protocolCheck(tt.id, o)
			if e == nil || !strings.Contains(e.Error(), tt.id) {
				t.Fatalf("mismatch accepted or unnamed: %v", e)
			}
		})
	}
}

var _ = publish.ErrUncertain
