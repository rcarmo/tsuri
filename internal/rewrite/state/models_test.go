package state

import (
	"bytes"
	"encoding/json"
	"sort"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func replaceField(t testing.TB, data []byte, field string, value []byte) []byte {
	t.Helper()
	var object map[string]json.RawMessage
	if e := json.Unmarshal(data, &object); e != nil {
		t.Fatal(e)
	}
	object[field] = value
	b, e := json.Marshal(object)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func rejectRequiredFields(t *testing.T, name string, data []byte, decode func([]byte) error) {
	t.Helper()
	var object map[string]json.RawMessage
	if e := json.Unmarshal(data, &object); e != nil {
		t.Fatal(e)
	}
	var keys []string
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		t.Run(name+"/missing-"+key, func(t *testing.T) {
			original := object[key]
			delete(object, key)
			b, e := json.Marshal(object)
			object[key] = original
			if e != nil {
				t.Fatal(e)
			}
			if e = decode(b); CodeOf(e) != CodeCorruptState {
				t.Fatalf("missing %s accepted: %v", key, e)
			}
		})
		t.Run(name+"/null-"+key, func(t *testing.T) {
			b := replaceField(t, data, key, []byte("null"))
			if e := decode(b); CodeOf(e) != CodeCorruptState {
				t.Fatalf("null %s accepted: %v", key, e)
			}
		})
	}
	unknown := replaceField(t, data, "unknown", []byte("0"))
	if e := decode(unknown); CodeOf(e) != CodeCorruptState {
		t.Fatal("unknown field accepted", name, e)
	}
}
func TestConfigRejectsReservedTitle(t *testing.T) {
	config := Config{Metadata: []string{"title"}}
	if err := config.Validate(); CodeOf(err) != CodeCorruptState {
		t.Fatalf("reserved metadata title accepted: %v", err)
	}
}

func TestStateRequiredJSONFields(t *testing.T) {
	p := pointerFixture(t, 1)
	encoded, e := EncodePointer(p)
	if e != nil {
		t.Fatal(e)
	}
	pointer := func(b []byte) error { _, e := DecodePointer(b, false); return e }
	rejectRequiredFields(t, "pointer", encoded, pointer)
	var object map[string]json.RawMessage
	if e = json.Unmarshal(encoded, &object); e != nil {
		t.Fatal(e)
	}
	for _, field := range []string{"config", "manifest"} {
		rejectRequiredFields(t, "pointer."+field, object[field], func(b []byte) error { return pointer(replaceField(t, encoded, field, b)) })
	}
	j, e := NewJournal(nil, Snapshot{Pointer: p, Digest: sum(encoded)}, "")
	if e != nil {
		t.Fatal(e)
	}
	j.Phase, j.CandidatePointer, j.Receipt = PhaseVerified, sum(encoded), receiptFor(j)
	journal, e := EncodeJournal(j)
	if e != nil {
		t.Fatal(e)
	}
	decodeJournal := func(b []byte) error { _, e := DecodeJournal(b); return e }
	rejectRequiredFields(t, "journal", journal, decodeJournal)
	if e = json.Unmarshal(journal, &object); e != nil {
		t.Fatal(e)
	}
	for _, field := range []string{"manifest", "receipt"} {
		rejectRequiredFields(t, "journal."+field, object[field], func(b []byte) error { return decodeJournal(replaceField(t, journal, field, b)) })
	}
}
func TestStateAdversarialModels(t *testing.T) {
	p := pointerFixture(t, 1)
	encoded, e := EncodePointer(p)
	if e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{`[64,0,null]`, `[64,1,[]]`, `[64,0,[],0]`, `[64,null,[]]`, `[64,0,[null]]`, `[65,0,[]]`} {
		if _, e = DecodePointer(replaceField(t, encoded, "docs", []byte(bad)), false); CodeOf(e) != CodeCorruptState {
			t.Fatal("bad root accepted", bad, e)
		}
	}
	for _, bad := range []string{`{"format_minor":1,"metadata":[]}`, `{"format_minor":0,"metadata":["z","a"]}`, `{"format_minor":0,"metadata":["a","a"]}`, `{"format_minor":0,"metadata":[""]}`} {
		if _, e = DecodePointer(replaceField(t, encoded, "config", []byte(bad)), false); CodeOf(e) != CodeCorruptState {
			t.Fatal("bad configuration accepted", bad, e)
		}
	}
	for _, raw := range [][]byte{[]byte(`{"schema":`), append(append([]byte(nil), encoded...), []byte(` true`)...), bytes.Replace(encoded, []byte(`"lineage":"lineage"`), []byte{'"', 'l', 'i', 'n', 'e', 'a', 'g', 'e', '"', ':', '"', 0xff, '"'}, 1), bytes.Replace(encoded, []byte(`"revision":1`), []byte(`"revision":1,"revision":2`), 1)} {
		if _, e = DecodePointer(raw, false); CodeOf(e) != CodeCorruptState {
			t.Fatal("bad JSON accepted", e)
		}
	}
	if _, e = DecodePointer(encoded, true); CodeOf(e) != CodeCorruptState {
		t.Fatal("unpublished pointer accepted as root", e)
	}
	j, e := NewJournal(nil, Snapshot{Pointer: p, Digest: sum(encoded)}, "")
	if e != nil {
		t.Fatal(e)
	}
	journal, e := EncodeJournal(j)
	if e != nil {
		t.Fatal(e)
	}
	for _, field := range []string{"schema", "analyser", "phase", "content_digest", "head_tag"} {
		if _, e = DecodeJournal(replaceField(t, journal, field, []byte(`"unknown"`))); CodeOf(e) != CodeCorruptState {
			t.Fatal("bad journal accepted", field, e)
		}
	}
}
func FuzzStateJSON(f *testing.F) {
	p := pointerFixture(f, 1)
	encoded, e := EncodePointer(p)
	if e != nil {
		f.Fatal(e)
	}
	j, e := NewJournal(nil, Snapshot{Pointer: p, Digest: sum(encoded)}, "")
	if e != nil {
		f.Fatal(e)
	}
	journal, e := EncodeJournal(j)
	if e != nil {
		f.Fatal(e)
	}
	// Non-empty ID, text and digest ranges exercise every private root key.
	d := format.Descriptor{Kind: format.KindDocLeaf, Digest: hashText("doc leaf"), StoredSize: 1, DecodedSize: 1}
	p.Docs = Root{Role: format.RoleDocs, Level: 1, Entries: []format.Entry{{Low: format.IDKey(0), High: format.IDKey(0), Child: d, Count: 1}}}
	d.Kind, d.Digest = format.KindKeyLeaf, hashText("key leaf")
	p.Keys = Root{Role: format.RoleKeys, Level: 1, Entries: []format.Entry{{Low: format.TextKey("a"), High: format.TextKey("a"), Child: d, Count: 1}}}
	d.Digest = hashText("url leaf")
	p.URLs = Root{Role: format.RoleKeys, Level: 1, Entries: []format.Entry{{Low: format.TextKey("/a"), High: format.TextKey("/a"), Child: d, Count: 1}}}
	d.Kind, d.Digest = format.KindIntervalLeaf, hashText("interval leaf")
	key := format.DigestKey(hashText("member"))
	p.Intervals = Root{Role: format.RoleIntervals, Level: 1, Entries: []format.Entry{{Low: key, High: key, Child: d, Count: 1}}}
	p.IDs.Next = 1
	p.Retained = []Generation{{Revision: p.Revision, Manifest: p.Manifest, Docs: p.Docs, Keys: p.Keys, URLs: p.URLs, PublishedAt: "2026-11-02T01:00:01Z"}}
	nonempty, e := EncodePointer(p)
	if e != nil {
		f.Fatal(e)
	}
	verified, e := NewJournal(nil, Snapshot{Pointer: p, Digest: sum(nonempty)}, "")
	if e != nil {
		f.Fatal(e)
	}
	verified.Phase, verified.CandidatePointer, verified.Receipt = PhaseVerified, sum(nonempty), receiptFor(verified)
	verifiedJSON, e := EncodeJournal(verified)
	if e != nil {
		f.Fatal(e)
	}
	for _, seed := range [][]byte{encoded, journal, nonempty, verifiedJSON, []byte("null"), []byte(`{"revision":1,"revision":2}`)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		for _, published := range []bool{false, true} {
			if p, e := DecodePointer(data, published); e == nil {
				canonical, e := EncodePointer(p)
				if e != nil {
					t.Fatal(e)
				}
				round, e := DecodePointer(canonical, published)
				if e != nil {
					t.Fatal(e)
				}
				again, e := EncodePointer(round)
				if e != nil || !bytes.Equal(canonical, again) {
					t.Fatal("pointer canonicalisation", e)
				}
			}
		}
		if j, e := DecodeJournal(data); e == nil {
			canonical, e := EncodeJournal(j)
			if e != nil {
				t.Fatal(e)
			}
			round, e := DecodeJournal(canonical)
			if e != nil {
				t.Fatal(e)
			}
			again, e := EncodeJournal(round)
			if e != nil || !bytes.Equal(canonical, again) {
				t.Fatal("journal canonicalisation", e)
			}
		}
	})
}
