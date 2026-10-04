package state

import (
	"bytes"
	"compress/gzip"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

func hex64(c string) string { return strings.Repeat(c, 64) }

func ref(c string) format.FileRef {
	d := hex64(c)
	return format.FileRef{Path: format.ManifestPath(d), Digest: d, Size: 1}
}

// candidate returns a valid state for revision rev of lineage t whose
// manifest digest repeats c.
func candidate(rev uint64, c string) *State {
	s := New("t", Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2})
	s.Revision = rev
	if rev > 0 {
		s.Manifest = ref(c)
		s.Head = headOf(c)
		s.IDs["a"] = 0
		s.NextID = 1
		s.Docs[0] = &Doc{ID: 0, SourceKey: "a", URL: "/a"}
	}
	return s
}

func headOf(c string) []byte {
	b, err := format.EncodeJSON(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: ref(c)})
	if err != nil {
		panic(err)
	}
	return b
}

func journal(phase string, rev uint64, parent, cand string) *Journal {
	j := &Journal{Phase: phase, Lineage: "t", Revision: rev, Candidate: ref(cand), CandTag: HeadTag(headOf(cand))}
	if parent != "" {
		j.Parent, j.ParentTag = ref(parent), HeadTag(headOf(parent))
	}
	if phase == PhaseVerified {
		t := time.Date(2026, 1, 1, 0, 0, int(rev), 0, time.UTC)
		j.VerifiedAt = &t
	}
	return j
}

func gz(text string) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write([]byte(text))
	w.Close()
	return buf.Bytes()
}

func TestRoundTripAndCorruption(t *testing.T) {
	s := candidate(1, "a")
	b, err := Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Unmarshal(b)
	if err != nil || back.Manifest != s.Manifest {
		t.Fatalf("round trip: %v", err)
	}
	for name, bad := range map[string][]byte{
		"not gzip":      []byte("{}"),
		"truncated":     b[:len(b)/2],
		"unknown field": gz(`{"schema":"tsuri-state-v1","extra":1}`),
		"wrong schema":  gz(`{"schema":"tsuri-state-v0"}`),
		"empty":         gz(`{}`),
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

func TestValidate(t *testing.T) {
	cases := map[string]func(s *State){
		"bounds without empty key": func(s *State) { s.Bounds["en"] = []string{"z"} },
		"empty bounds":             func(s *State) { s.Bounds["en"] = []string{} },
		"bounds not ascending":     func(s *State) { s.Bounds["en"] = []string{"", "m", "m"} },
		"postings off bounds":      func(s *State) { s.Bounds["en"] = []string{""}; s.Postings["en"] = map[string]format.DirEntry{"q": {}} },
		"postings without bounds":  func(s *State) { s.Postings["pt"] = map[string]format.DirEntry{"": {}} },
		"docs per leaf too large":  func(s *State) { s.Options.DocsPerLeaf = 1 << 32 },
		"docs per leaf zero":       func(s *State) { s.Options.DocsPerLeaf = 0 },
		"leaf bytes zero":          func(s *State) { s.Options.LeafBytes = 0 },
		"fanout one":               func(s *State) { s.Options.Fanout = 1 },
		"fanout too large":         func(s *State) { s.Options.Fanout = MaxFanout + 1 },
		"no live documents":        func(s *State) { s.Docs = map[uint32]*Doc{} },
		"duplicate URL":            func(s *State) { s.IDs["b"] = 1; s.NextID = 2; s.Docs[1] = &Doc{ID: 1, SourceKey: "b", URL: "/a"} },
		"shared ID":                func(s *State) { s.IDs["b"] = 0 },
		"exhausted early":          func(s *State) { s.Exhausted = true },
		"ID past next":             func(s *State) { s.IDs["b"] = 5 },
		"registry mismatch":        func(s *State) { s.Docs[0].SourceKey = "b" },
		"revision without head":    func(s *State) { s.Head = nil },
		"head of another manifest": func(s *State) { s.Head = headOf("other") },
		"head that is not a head":  func(s *State) { s.Head = []byte(`{"head":1}`) },
		"client the head omits": func(s *State) {
			var files []format.ClientFile
			for _, n := range format.ClientNames {
				files = append(files, format.ClientFile{Name: n, Data: []byte(n)})
			}
			refs, err := format.ClientRefs(files)
			if err != nil {
				panic(err)
			}
			s.Client = refs
			for _, r := range refs {
				s.Inventory[r.Path] = r.Size
			}
		},
		"revision without manifest": func(s *State) {
			s.Manifest = format.FileRef{}
		},
		"empty lineage": func(s *State) { s.Lineage = "" },
	}
	for name, mutate := range cases {
		s := candidate(1, "a")
		mutate(s)
		if err := s.Validate(); CodeOf(err) != CodeCorrupt {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := New("t", Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2}).Validate(); err != nil {
		t.Errorf("new state: %v", err)
	}
	if err := candidate(math.MaxUint64, "a").Validate(); err != nil {
		t.Errorf("last revision is a valid state: %v", err)
	}
}

func TestJournalValidation(t *testing.T) {
	d := DirStore{Dir: t.TempDir()}
	for name, text := range map[string]string{
		"empty":            `{}`,
		"unknown field":    `{"phase":"prepared","extra":1}`,
		"unknown phase":    `{"phase":"done","lineage":"t","revision":1}`,
		"not json":         `phase`,
		"parent tag alone": `{"phase":"prepared","lineage":"t","revision":2,"candidate":{"path":"m","digest":"` + hex64("b") + `","size":1},"candidate_etag":"` + hex64("b") + `","parent_etag":"` + hex64("a") + `"}`,
	} {
		if err := os.WriteFile(filepath.Join(d.Dir, "journal.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Journal(); CodeOf(err) != CodeCorrupt {
			t.Errorf("%s: %v", name, err)
		}
		if err := d.CheckNotBlocked(); err == nil {
			t.Errorf("%s: a corrupt journal does not block", name)
		}
	}
	for name, j := range map[string]*Journal{
		"empty":                  {},
		"first with parent":      journal(PhasePrepared, 1, "a", "b"),
		"later without parent":   journal(PhasePrepared, 2, "", "b"),
		"parent equals candiate": journal(PhasePrepared, 2, "b", "b"),
	} {
		if err := d.SaveJournal(j); CodeOf(err) != CodeCorrupt {
			t.Errorf("save %s: %v", name, err)
		}
	}
}

func TestCommitChecksReceipts(t *testing.T) {
	d := DirStore{Dir: t.TempDir()}
	c := candidate(1, "a")
	ok := Receipt{Lineage: "t", Revision: 1, Candidate: c.Manifest, Verified: true}
	if err := d.Commit(ok); CodeOf(err) != CodeInvalidReceipt {
		t.Fatalf("commit without candidate or journal: %v", err)
	}
	if err := d.SaveCandidate(c); err != nil {
		t.Fatal(err)
	}
	if err := d.Commit(ok); CodeOf(err) != CodeInvalidReceipt {
		t.Fatalf("commit without journal: %v", err)
	}
	if err := d.SaveJournal(journal(PhaseHeadVisible, 1, "", "a")); err != nil {
		t.Fatal(err)
	}
	if err := d.Commit(ok); CodeOf(err) != CodeInvalidReceipt {
		t.Fatalf("commit with an unverified journal: %v", err)
	}
	if err := d.SaveJournal(journal(PhaseVerified, 1, "", "a")); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]Receipt{
		"dry run":        {Lineage: "t", Revision: 1, Candidate: c.Manifest, Verified: true, DryRun: true},
		"unverified":     {Lineage: "t", Revision: 1, Candidate: c.Manifest},
		"other manifest": {Lineage: "t", Revision: 1, Candidate: ref("b"), Verified: true},
		"other revision": {Lineage: "t", Revision: 2, Candidate: c.Manifest, Verified: true},
		"other lineage":  {Lineage: "u", Revision: 1, Candidate: c.Manifest, Verified: true},
		"other parent":   {Lineage: "t", Revision: 1, Parent: ref("c"), Candidate: c.Manifest, Verified: true},
	} {
		if err := d.Commit(r); CodeOf(err) != CodeInvalidReceipt {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, found, _ := d.Published(); found {
		t.Fatal("a rejected receipt promoted state")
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
	if err := d.Commit(ok); err != nil {
		t.Fatalf("retrying a finished commit: %v", err)
	}
	// The next candidate must follow the published revision and lineage.
	for name, next := range map[string]*State{
		"skipped revision": candidate(3, "d"),
		"other lineage":    func() *State { s := candidate(2, "d"); s.Lineage = "u"; return s }(),
	} {
		if err := d.SaveCandidate(next); err != nil {
			t.Fatal(err)
		}
		j := journal(PhaseVerified, next.Revision, "a", "d")
		j.Lineage = next.Lineage
		if err := d.SaveJournal(j); err != nil {
			t.Fatal(err)
		}
		r := Receipt{Lineage: next.Lineage, Revision: next.Revision, Parent: c.Manifest, Candidate: next.Manifest, Verified: true}
		if err := d.Commit(r); CodeOf(err) != CodeInvalidReceipt {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
}

func TestInterruptedPromotionSettles(t *testing.T) {
	d := DirStore{Dir: t.TempDir()}
	c := candidate(1, "a")
	if err := d.SaveCandidate(c); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveJournal(journal(PhaseVerified, 1, "", "a")); err != nil {
		t.Fatal(err)
	}
	// Crash after the rename, before the journal is removed.
	if err := os.Rename(d.path("candidate.json.gz"), d.path("published.json.gz")); err != nil {
		t.Fatal(err)
	}
	r := Receipt{Lineage: "t", Revision: 1, Candidate: c.Manifest, Verified: true}
	if err := d.Commit(r); err != nil {
		t.Fatalf("retried commit: %v", err)
	}
	if j, _ := d.Journal(); j != nil {
		t.Fatal("journal kept")
	}
	// The same interruption also settles through CheckNotBlocked.
	if err := d.SaveJournal(journal(PhaseVerified, 1, "", "a")); err != nil {
		t.Fatal(err)
	}
	if err := d.CheckNotBlocked(); err != nil {
		t.Fatalf("settle: %v", err)
	}
	// A verified journal for another generation without a candidate is corrupt.
	if err := d.SaveJournal(journal(PhaseVerified, 2, "a", "b")); err != nil {
		t.Fatal(err)
	}
	if err := d.CheckNotBlocked(); CodeOf(err) != CodeCorrupt {
		t.Fatalf("lost candidate: %v", err)
	}
}

func TestJournalBlocking(t *testing.T) {
	d := DirStore{Dir: t.TempDir()}
	if err := d.SaveCandidate(candidate(1, "a")); err != nil {
		t.Fatal(err)
	}
	for phase, blocks := range map[string]bool{
		PhasePrepared: false, PhaseObjectsVerified: false, PhaseSwapPending: true,
		PhaseHeadVisible: true, PhaseVerified: true, PhaseConflict: true,
	} {
		if err := d.SaveJournal(journal(phase, 1, "", "a")); err != nil {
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

func TestOversizedJournalIsCorrupt(t *testing.T) {
	d := DirStore{Dir: t.TempDir()}
	big := make([]byte, MaxJournal+1)
	for i := range big {
		big[i] = ' '
	}
	if err := os.WriteFile(filepath.Join(d.Dir, "journal.json"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Journal(); CodeOf(err) != CodeCorrupt {
		t.Fatalf("oversized journal: %v", err)
	}
}
