package state

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func candidate(rev uint64, digest string) *State {
	s := New("t", Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2})
	s.Revision = rev
	s.Manifest = format.FileRef{Path: format.ManifestPath(digest), Digest: digest, Size: 1}
	return s
}

func TestRoundTripAndCorruption(t *testing.T) {
	s := candidate(1, "aa")
	b, err := Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Unmarshal(b)
	if err != nil || back.Manifest != s.Manifest {
		t.Fatalf("round trip: %v", err)
	}
	gz := func(text string) []byte {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		w.Write([]byte(text))
		w.Close()
		return buf.Bytes()
	}
	for name, bad := range map[string][]byte{
		"not gzip":      []byte("{}"),
		"truncated":     b[:len(b)/2],
		"unknown field": gz(`{"schema":"tsuri-state-v1","extra":1}`),
		"wrong schema":  gz(`{"schema":"tsuri-state-v0"}`),
	} {
		if _, err := Unmarshal(bad); CodeOf(err) != CodeCorrupt {
			t.Errorf("%s: %v", name, err)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "published.json.gz"), []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (DirStore{Dir: dir}).Published(); CodeOf(err) != CodeCorrupt {
		t.Fatalf("corrupt published state: %v", err)
	}
}

func TestCommitChecksReceipts(t *testing.T) {
	d := DirStore{Dir: t.TempDir()}
	c := candidate(1, "aa")
	ok := Receipt{Lineage: "t", Revision: 1, Candidate: c.Manifest, Verified: true}
	if err := d.Commit(ok); CodeOf(err) != CodeInvalidReceipt {
		t.Fatalf("commit without candidate: %v", err)
	}
	if err := d.SaveCandidate(c); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]Receipt{
		"dry run":        {Lineage: "t", Revision: 1, Candidate: c.Manifest, Verified: true, DryRun: true},
		"unverified":     {Lineage: "t", Revision: 1, Candidate: c.Manifest},
		"other manifest": {Lineage: "t", Revision: 1, Candidate: candidate(1, "bb").Manifest, Verified: true},
		"other revision": {Lineage: "t", Revision: 2, Candidate: c.Manifest, Verified: true},
		"other lineage":  {Lineage: "u", Revision: 1, Candidate: c.Manifest, Verified: true},
		"other parent":   {Lineage: "t", Revision: 1, Parent: candidate(0, "cc").Manifest, Candidate: c.Manifest, Verified: true},
	} {
		if err := d.Commit(r); CodeOf(err) != CodeInvalidReceipt {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, found, _ := d.Published(); found {
		t.Fatal("a rejected receipt promoted state")
	}
	if err := d.SaveJournal(&Journal{Phase: PhaseVerified, Candidate: c.Manifest}); err != nil {
		t.Fatal(err)
	}
	if err := d.Commit(ok); err != nil {
		t.Fatal(err)
	}
	pub, found, err := d.Published()
	if err != nil || !found || pub.Manifest != c.Manifest {
		t.Fatalf("promoted: %v %v", found, err)
	}
	if j, _ := d.Journal(); j != nil {
		t.Fatal("commit kept the journal")
	}
	// The next candidate must name the published parent.
	next := candidate(2, "dd")
	if err := d.SaveCandidate(next); err != nil {
		t.Fatal(err)
	}
	if err := d.Commit(Receipt{Lineage: "t", Revision: 2, Candidate: next.Manifest, Verified: true}); CodeOf(err) != CodeInvalidReceipt {
		t.Fatalf("missing parent accepted: %v", err)
	}
}

func TestJournalBlocking(t *testing.T) {
	d := DirStore{Dir: t.TempDir()}
	for phase, blocks := range map[string]bool{
		PhasePrepared: false, PhaseObjectsVerified: false,
		PhaseHeadVisible: true, PhaseVerified: true, PhaseConflict: true,
	} {
		if err := d.SaveJournal(&Journal{Phase: phase}); err != nil {
			t.Fatal(err)
		}
		err := d.CheckNotBlocked()
		if blocks != (CodeOf(err) == CodeBlocked) {
			t.Errorf("%s: %v", phase, err)
		}
	}
	if err := d.ClearJournal(); err != nil || d.CheckNotBlocked() != nil {
		t.Fatalf("clear: %v", err)
	}
}

func TestRange(t *testing.T) {
	s := New("t", Options{})
	s.Bounds["en"] = []string{"", "h", "p"}
	for key, want := range map[string]string{"a": "", "h": "h", "ho": "h", "p": "p", "z": "p"} {
		if got := s.Range("en", key); got != want {
			t.Errorf("%s: %q", key, got)
		}
	}
}
