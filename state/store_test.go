package state

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func sampleDesc(kind format.Kind, fill byte) format.Descriptor {
	return format.Descriptor{
		Kind:        kind,
		Digest:      format.Digest(strings.Repeat(string([]byte{fill}), 64)),
		StoredSize:  128,
		DecodedSize: 256,
	}
}

func TestBinaryRegistryAndKeyPruning(t *testing.T) {
	reg := Registry{
		Next: 7,
		Quarantine: []ReleasedID{
			{ID: 1, Key: "expired/a.html", Revision: 2},
			{ID: 4, Key: "protected/b.html", Revision: 5},
		},
	}
	raw, err := EncodeRegistry(reg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeRegistry(raw)
	if err != nil || !reflect.DeepEqual(got, reg) {
		t.Fatalf("DecodeRegistry = %+v, %v; want %+v", got, err, reg)
	}

	pruned := reg.PruneExpiredKeys([]uint64{4, 5})
	if pruned.Quarantine[0].Key != "" || pruned.Quarantine[1].Key != "protected/b.html" {
		t.Fatalf("PruneExpiredKeys = %+v", pruned.Quarantine)
	}
	rawPruned, err := EncodeRegistry(pruned)
	if err != nil {
		t.Fatal(err)
	}
	decodedPruned, err := DecodeRegistry(rawPruned)
	if err != nil || !reflect.DeepEqual(decodedPruned, pruned) {
		t.Fatalf("DecodeRegistry pruned = %+v, %v", decodedPruned, err)
	}
	_, assigned, err := decodedPruned.Allocate([]string{"new/c.html"}, nil, []uint64{4, 5})
	if err != nil || assigned["new/c.html"] != 1 {
		t.Fatalf("pruned free ID was not reused lowest-first: %v %v", assigned, err)
	}
}

func TestRecordAndTermStreamCacheRoundTrip(t *testing.T) {
	docs := []CachedDoc{
		{
			SourceKey:   "p/0002.html",
			DocID:       2,
			URL:         "/p/0002/",
			Profile:     "pt",
			Fingerprint: sampleDesc(format.KindFragment, 'a').Digest,
			Fragment:    sampleDesc(format.KindFragment, 'b'),
			FieldWords:  []format.FieldWords{{Field: 0, Words: 420}, {Field: 1, Words: 4}},
			Filters:     []format.Filter{{Field: "tag", Values: []string{"go", "search"}}},
			Sorts:       []format.DocSort{{Field: "date", Type: 0, Value: "20261105"}},
			FieldKeys:   []format.FieldKeys{{Field: "body", Keys: []string{"busc", "indice", "indicar"}}},
		},
		{
			SourceKey:   "p/0001.html",
			DocID:       1,
			URL:         "/p/0001/",
			Profile:     "en",
			Fingerprint: sampleDesc(format.KindFragment, 'c').Digest,
			Fragment:    sampleDesc(format.KindFragment, 'd'),
			FieldWords:  []format.FieldWords{{Field: 0, Words: 1980}},
		},
	}
	raw, err := EncodeRecords(docs)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeRecords(raw)
	if err != nil || len(got) != 2 || got[0].SourceKey != "p/0001.html" || got[1].SourceKey != "p/0002.html" {
		t.Fatalf("DecodeRecords = %+v, %v", got, err)
	}
	if !reflect.DeepEqual(got[1], docs[0]) {
		t.Fatalf("CachedDoc mismatch: got %+v, want %+v", got[1], docs[0])
	}

	dir := t.TempDir()
	tf, err := os.Create(filepath.Join(dir, "terms.bin"))
	if err != nil {
		t.Fatal(err)
	}
	tw, err := NewTermStreamWriter(tf)
	if err != nil {
		t.Fatal(err)
	}
	rows := []CachedTermRow{
		{Profile: "en", Key: "apple", Field: "body", RawCBOR: []byte{1, 2, 3}},
		{Profile: "en", Key: "applet", Field: "body", RawCBOR: []byte{4, 5}},
		{Profile: "en", Key: "applet", Field: "title", RawCBOR: []byte{6}},
		{Profile: "pt", Key: "agua", Field: "body", RawCBOR: []byte{7, 8, 9}},
	}
	for _, row := range rows {
		if err := tw.WriteRow(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Finish(); err != nil {
		t.Fatal(err)
	}

	rf, err := os.Open(filepath.Join(dir, "terms.bin"))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := NewTermStreamReader(rf)
	if err != nil {
		t.Fatal(err)
	}
	var readBack []CachedTermRow
	for {
		row, ok, err := tr.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		readBack = append(readBack, row)
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(readBack, rows) {
		t.Fatalf("TermStreamReader = %+v, want %+v", readBack, rows)
	}
}

func TestStoreThreeStateJournalAndSettleRecovery(t *testing.T) {
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	indexDir := filepath.Join(base, "index")
	if _, err := Open(stateDir, filepath.Join(stateDir, "sub")); CodeOf(err) != CodeInvalidPlan {
		t.Fatalf("overlapping paths accepted: %v", err)
	}
	s, err := Open(stateDir, indexDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(indexDir, 0o755); err != nil {
		t.Fatal(err)
	}

	manifestDesc := sampleDesc(format.KindManifest, '1')
	headBytes := []byte(`{"schema":"tsuri-head-v1"}`)
	headTag := sum(headBytes)
	ts := "2026-11-05T12:00:00Z"
	ptr := Pointer{
		Schema:   PointerSchema,
		Lineage:  "test",
		Revision: 1,
		Analyser: format.Analyser,
		Config:   Config{FormatMinor: format.Minor, Metadata: []string{}},
		Manifest: manifestDesc,
		HeadTag:  headTag,
		Retained: []Generation{{Revision: 1, Manifest: manifestDesc, PublishedAt: ts}},
	}

	// Simulate crash at objects-written BEFORE head.json is replaced: Root must stay nil.
	err = s.WithLock(context.Background(), func(tx *Locked) error {
		snap, e := tx.WriteCandidate(ptr)
		if e != nil {
			return e
		}
		if e := tx.WriteCandidateIDs(Registry{Next: 1}); e != nil {
			return e
		}
		return tx.WriteJournal(Journal{
			Schema:           JournalSchema,
			Phase:            PhaseObjectsWritten,
			Lineage:          "test",
			Revision:         1,
			Manifest:         manifestDesc,
			HeadTag:          headTag,
			CandidatePointer: snap.Digest,
			PublishedAt:      ts,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	rootSnap, err := s.Root(context.Background())
	if err != nil || rootSnap != nil {
		t.Fatalf("uncommitted objects-written promoted prematurely: %+v %v", rootSnap, err)
	}

	// Simulate crash AFTER atomic head.json rename in indexDir BEFORE journal PhaseHeadReplaced:
	// Settle on next WithLock detects matching head.json digest and promotes automatically.
	if err := os.WriteFile(filepath.Join(indexDir, "head.json"), headBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	err = s.WithLock(context.Background(), func(tx *Locked) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	rootSnap, err = s.Root(context.Background())
	if err != nil || rootSnap == nil || rootSnap.Pointer.Revision != 1 {
		t.Fatalf("Settle did not promote live head.json candidate: %+v %v", rootSnap, err)
	}
	j, err := s.Journal(context.Background())
	if err != nil || j != nil {
		t.Fatalf("journal not cleared after Settle: %+v %v", j, err)
	}
	ids, err := s.ReadIDs(context.Background())
	if err != nil || ids.Next != 1 || !bytes.Equal([]byte(rootSnap.Pointer.HeadTag), []byte(headTag)) {
		t.Fatalf("ids.bin not promoted: %+v %v", ids, err)
	}
}
