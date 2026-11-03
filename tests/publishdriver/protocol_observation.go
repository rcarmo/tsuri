package publishdriver

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

// protocolObservation contains captured protocol results, not expected outcomes.
// The shared BDD callbacks and native sensitivity tests use the same checks.
type protocolObservation struct {
	err, prepareErr, publishErr, readyErr, commitErr error
	receipt                                          *state.Receipt
	journal                                          *state.Journal
	root, parent, candidate                          *state.Snapshot
	parentHead, candidateHead, head                  []byte
	parentETag                                       string
	ops                                              []string
	public                                           []format.Descriptor
	manifest                                         format.Descriptor
	manifestExists                                   bool
	urls                                             []string
	privateOutside, publicOnly, privateIntact        bool
	dryErr, unverifiedErr                            error
	privateUnchanged                                 bool
	committed, foreign                               bool
}

var errProtocolSmoke = errors.New("smoke: expected result missing")

func protocolCheck(id string, o protocolObservation) error {
	unchanged := o.parent != nil && protocolDigest(o.root) == protocolDigest(o.parent)
	candidate := o.candidate != nil
	receipt := protocolReceipt(o)
	verified := receipt && o.journal != nil && o.journal.Phase == state.PhaseVerified && o.journal.Receipt == *o.receipt && o.journal.CandidatePointer == protocolDigest(o.candidate)
	guards := switches(o.ops)
	manifestPut := slices.Index(o.ops, "put "+o.manifest.Path())
	manifestRead := slices.Index(o.ops, "read "+o.manifest.Path())
	firstSwap := slices.IndexFunc(o.ops, func(s string) bool { return strings.HasPrefix(s, "swap ") })
	readBack := firstSwap >= 0 && slices.Index(o.ops[firstSwap+1:], "head") >= 0
	ok := false
	switch id {
	case "A-SC012-001":
		ok = state.CodeOf(o.err) == "upload" && o.receipt == nil && !o.manifestExists && len(o.parentHead) > 0 && bytes.Equal(o.head, o.parentHead) && len(guards) == 0
	case "A-SC012-002":
		ok = o.err == nil && slices.Equal(o.urls, []string{"/a.html"})
	case "A-SC012-003":
		ok = unchanged && candidate && o.journal != nil && o.journal.Phase == state.PhasePrepared && o.journal.Manifest == o.candidate.Pointer.Manifest && o.readyErr == nil
	case "A-SC012-004":
		dependencies := 0
		ok = manifestPut > 0
		for _, d := range o.public {
			if d.Kind == format.KindManifest {
				continue
			}
			dependencies++
			put, read := slices.Index(o.ops, "put "+d.Path()), slices.Index(o.ops, "read "+d.Path())
			ok = ok && put >= 0 && read > put && read < manifestPut
		}
		ok = ok && dependencies > 0
	case "A-SC012-005":
		if o.committed {
			ok = o.commitErr == nil && receipt && protocolDigest(o.root) == protocolDigest(o.candidate) && o.journal == nil && o.readyErr == nil
		} else {
			ok = o.err == nil && verified && unchanged && bytes.Equal(o.head, o.candidateHead) && manifestRead > manifestPut && manifestPut >= 0 && firstSwap > manifestRead && slices.Equal(guards, []string{o.parentETag})
		}
	case "A-SC013-001", "A-SC013-002":
		expected := []string{o.parentETag}
		if id == "A-SC013-002" {
			expected = append(expected, o.parentETag)
		}
		ok = o.err == nil && verified && unchanged && bytes.Equal(o.head, o.candidateHead) && readBack && slices.Equal(guards, expected)
		if id == "A-SC013-002" {
			second := -1
			if firstSwap >= 0 {
				for i := firstSwap + 1; i < len(o.ops); i++ {
					if strings.HasPrefix(o.ops[i], "swap ") {
						second = i
						break
					}
				}
			}
			ok = ok && second > firstSwap && slices.Contains(o.ops[firstSwap+1:max(firstSwap+1, second)], "head")
		}
	case "A-SC013-003":
		ok = state.CodeOf(o.err) == state.CodeConflict && o.receipt == nil && bytes.Equal(o.head, o.candidateHead) && unchanged && o.journal != nil && o.journal.Phase == state.PhaseConflict && state.CodeOf(o.prepareErr) == state.CodeBlocked && slices.Equal(guards, []string{o.parentETag}) && readBack
	case "A-SC013-004":
		ok = state.CodeOf(o.dryErr) == state.CodeInvalidReceipt && state.CodeOf(o.unverifiedErr) == state.CodeInvalidReceipt && unchanged && o.privateUnchanged
	case "A-SC018-001":
		j := o.journal
		ok = state.CodeOf(o.err) == "verification" && errors.Is(o.err, errProtocolSmoke) && o.receipt == nil && unchanged && candidate && j != nil
		if ok {
			ok = j.Phase == state.PhaseVisible && j.Manifest == o.candidate.Pointer.Manifest && j.HeadTag == o.candidate.Pointer.HeadTag && j.ParentManifest == o.parent.Pointer.Manifest.Digest && j.ParentHeadTag == o.parent.Pointer.HeadTag && j.ParentPointer == o.parent.Digest && bytes.Equal(o.head, o.candidateHead)
		}
	case "A-SC018-002":
		ok = state.CodeOf(o.prepareErr) == state.CodeBlocked && state.CodeOf(o.publishErr) == state.CodeBlocked && unchanged
	case "A-SC018-003":
		ok = unchanged && candidate && o.privateOutside && o.publicOnly && o.privateIntact
	case "A-SC018-004":
		if o.committed {
			ok = o.commitErr == nil && receipt && protocolDigest(o.root) == protocolDigest(o.candidate) && o.journal == nil && o.readyErr == nil
		} else {
			ok = o.err == nil && verified && unchanged && bytes.Equal(o.head, o.candidateHead)
		}
	case "A-SC018-005":
		noWrites := !slices.ContainsFunc(o.ops, func(s string) bool { return strings.HasPrefix(s, "put ") })
		if o.foreign {
			ok = state.CodeOf(o.err) == state.CodeConflict && unchanged && bytes.Equal(o.head, o.candidateHead) && len(guards) == 0 && noWrites && o.privateIntact
		} else {
			ok = o.err == nil && unchanged && bytes.Equal(o.head, o.parentHead) && o.journal == nil && noWrites && slices.Equal(guards, []string{o.parentETag}) && o.privateIntact && slices.Equal(o.urls, []string{"/a.html"})
		}
	}
	if !ok {
		return fmt.Errorf("%s protocol observation mismatch: error=%v root=%s journal=%+v ops=%v", id, o.err, protocolDigest(o.root), o.journal, o.ops)
	}
	return nil
}

func protocolDigest(s *state.Snapshot) format.Digest {
	if s == nil {
		return ""
	}
	return s.Digest
}
func protocolReceipt(o protocolObservation) bool {
	return o.receipt != nil && o.receipt.Verified && !o.receipt.DryRun && o.candidate != nil &&
		o.receipt.Manifest == o.candidate.Pointer.Manifest.Digest && o.receipt.HeadTag == o.candidate.Pointer.HeadTag &&
		o.receipt.Lineage == o.candidate.Pointer.Lineage && o.receipt.Revision == o.candidate.Pointer.Revision &&
		o.parent != nil && o.receipt.ParentManifest == o.parent.Pointer.Manifest.Digest
}
func switches(ops []string) []string {
	var out []string
	for _, op := range ops {
		if strings.HasPrefix(op, "swap ") {
			out = append(out, strings.TrimPrefix(op, "swap "))
		}
	}
	return out
}
