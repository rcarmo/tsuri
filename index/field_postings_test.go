package index

import (
	"encoding/json"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
)

func fieldFixture() []FieldDocument {
	a := func(words uint32, key string, pos uint32, weight uint8) analysis.Analysis {
		out := analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: words, Terms: []analysis.Term{}}
		if key != "" {
			out.Terms = append(out.Terms, analysis.Term{Key: key, Surface: key, Position: pos, Weight: weight, Origin: "body", Kind: analysis.KindWord})
		}
		return out
	}
	return []FieldDocument{
		{ID: 8, Fields: []FieldAnalysis{{Name: "title", Analysis: a(2, "heron", 0, 48)}, {Name: "body", Analysis: a(4, "heron", 3, 24)}, {Name: "meta:description", Analysis: a(1, "heron", 0, 24)}}},
		{ID: ^uint32(0), Fields: []FieldAnalysis{{Name: "body", Analysis: a(0, "", 0, 0)}, {Name: "title", Analysis: a(1, "heron", 0, 48)}}},
	}
}

func TestFieldPostingsLocalIdentity(t *testing.T) {
	input := fieldFixture()
	before, _ := json.Marshal(input)
	got, err := PostingsByField(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("A-SC029-003 fields=%d want3", len(got))
	}
	wantNames := []string{"body", "meta:description", "title"}
	wantLengths := [][]FieldLength{{{ID: 8, Words: 4}, {ID: ^uint32(0), Words: 0}}, {{ID: 8, Words: 1}}, {{ID: 8, Words: 2}, {ID: ^uint32(0), Words: 1}}}
	for i, f := range got {
		if f.Name != wantNames[i] || f.Analyser != analysis.AnalyserVersion || f.Profile != "en" || !reflect.DeepEqual(f.Lengths, wantLengths[i]) {
			t.Fatalf("A-SC029-003 field%d %+v", i, f)
		}
		if len(f.Terms) != 1 || f.Terms[0].Key != "heron" {
			t.Fatalf("A-SC029-003 terms%+v", f.Terms)
		}
		occ := f.Terms[0].Occurrences()
		wantCount := 1
		if i == 2 {
			wantCount = 2
		}
		if len(occ) != wantCount {
			t.Fatalf("A-SC029-003 occurrences%v", occ)
		}
		for j, o := range occ {
			wantPos := uint32(0)
			if i == 0 {
				wantPos = 3
			}
			wantID := uint32(8)
			if j == 1 {
				wantID = ^uint32(0)
			}
			if o.DocID != wantID || o.Position != wantPos {
				t.Fatalf("A-SC029-003 local occurrence %+v", o)
			}
		}
	}
	after, _ := json.Marshal(input)
	if string(before) != string(after) {
		t.Fatal("A-SC029-003 input changed")
	}
	reordered := fieldFixture()
	reordered[0], reordered[1] = reordered[1], reordered[0]
	again, err := PostingsByField(reordered)
	if err != nil || !reflect.DeepEqual(got, again) {
		t.Fatal("A-SC029-003 input order changed output", err)
	}
	got[0].Terms[0].Surfaces[0] = "changed"
	got[0].Terms[0].Docs[0].Runs[0].Positions[0] = 99
	got[0].Lengths[0].Words = 99
	fresh, err := PostingsByField(input)
	if err != nil || !reflect.DeepEqual(fresh, again) {
		t.Fatal("A-SC029-003 output aliases input", err)
	}
}

func TestFieldPostingsInvalid(t *testing.T) {
	for _, mode := range []string{"duplicate document", "duplicate field", "invalid field", "empty meta name", "reserved meta", "version", "profile", "position", "empty key", "empty surface", "malformed key"} {
		t.Run(mode, func(t *testing.T) {
			docs := fieldFixture()
			switch mode {
			case "duplicate document":
				docs = append(docs, docs[0])
			case "duplicate field":
				docs[0].Fields = append(docs[0].Fields, docs[0].Fields[0])
			case "invalid field":
				docs[0].Fields[0].Name = "url"
			case "empty meta name":
				docs[0].Fields[0].Name = "meta:"
			case "reserved meta":
				docs[0].Fields[0].Name = "meta:title"
			case "version":
				docs[0].Fields[0].Analysis.Version = "other"
			case "profile":
				docs[0].Fields[0].Analysis.Profile = "pt"
			case "position":
				docs[0].Fields[0].Analysis.Terms[0].Position = 2
			case "empty key":
				docs[0].Fields[0].Analysis.Terms[0].Key = ""
			case "empty surface":
				docs[0].Fields[0].Analysis.Terms[0].Surface = ""
			case "malformed key":
				docs[0].Fields[0].Analysis.Terms[0].Key = string([]byte{0xff})
			}
			out, err := PostingsByField(docs)
			if err == nil || out != nil {
				t.Fatalf("A-SC029-004 accepted %s output%v err%v", mode, out, err)
			}
		})
	}
}
