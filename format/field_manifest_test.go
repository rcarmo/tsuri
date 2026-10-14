package format

import (
	"encoding/json"
	"strings"
	"testing"
)

func fieldManifestJSON(t *testing.T) []byte {
	t.Helper()
	d := Descriptor{Kind: KindDirectory, Digest: strings.Repeat("a", 64), StoredSize: 1, DecodedSize: 1}
	field := func(name string, docs uint32, words uint64, postings Descriptor) map[string]any {
		return map[string]any{"name": name, "documents": docs, "total_words": words, "postings": postings, "query_stats": d}
	}
	m := map[string]any{"schema": "tsuri-manifest-v5", "format": Version{Major: Major}, "analyser": "a", "ranking": "r", "lineage": "l", "revision": 1, "documents": Descriptor{}, "languages": []any{map[string]any{"profile": "en", "documents": 2, "total_words": 4, "postings": Descriptor{}, "query_stats": d, "query_values": d, "fragment_refs": d, "fields": []any{field("body", 2, 4, d), field("meta:description", 1, 0, Descriptor{}), field("title", 2, 2, d)}}}}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func decodeFieldManifest(b []byte) (*Manifest, error) {
	var m Manifest
	if err := decodeStrictJSON(b, &m); err != nil {
		return nil, err
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func TestFieldManifestAdmission(t *testing.T) {
	raw := fieldManifestJSON(t)
	m, err := decodeFieldManifest(raw)
	if err != nil {
		t.Fatalf("A-SC029-007 field manifest: %v", err)
	}
	if !IsColumnManifest(m.Schema) || !HasHotPostings(m.Schema) {
		t.Fatal("field schema lacks column/hot admission")
	}
	round, err := EncodeJSON(m)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	_ = json.Unmarshal(raw, &a)
	_ = json.Unmarshal(round, &b)
	if string(mustJSON(t, a)) != string(mustJSON(t, b)) {
		t.Fatalf("field roots lost on roundtrip: %s", round)
	}
	for _, schema := range []string{ManifestSchema, ColumnManifestSchema, HotManifestSchema, QueryManifestSchema} {
		var obj map[string]any
		_ = json.Unmarshal(raw, &obj)
		obj["schema"] = schema
		if _, err := decodeFieldManifest(mustJSON(t, obj)); err == nil {
			t.Fatalf("%s admitted fields", schema)
		}
	}
}

func TestEmptyFieldManifestAllowedOnlyForV5(t *testing.T) {
	m := Manifest{Schema: FieldManifestSchema, Format: Version{Major: Major, Minor: Minor}, Analyser: "a", Ranking: "r", Lineage: "l", Revision: 1}
	if err := m.Validate(); err != nil {
		t.Fatalf("empty v5 corpus rejected: %v", err)
	}
	m.Schema = QueryManifestSchema
	if err := m.Validate(); err == nil {
		t.Fatal("empty v4 column manifest accepted")
	}
}

func TestFieldManifestInvalid(t *testing.T) {
	for _, mode := range []string{"missing", "no-body", "no-title", "duplicate", "order", "bad-name", "reserved", "nul", "zero-docs", "too-many", "body-count", "body-words", "bad-postings", "bad-stats", "missing-stats", "legacy-postings"} {
		t.Run(mode, func(t *testing.T) {
			var obj map[string]any
			_ = json.Unmarshal(fieldManifestJSON(t), &obj)
			l := obj["languages"].([]any)[0].(map[string]any)
			fields := l["fields"].([]any)
			body := fields[0].(map[string]any)
			meta := fields[1].(map[string]any)
			switch mode {
			case "missing":
				delete(l, "fields")
			case "no-body":
				l["fields"] = fields[1:]
			case "no-title":
				l["fields"] = fields[:2]
			case "duplicate":
				meta["name"] = "body"
			case "order":
				fields[0], fields[1] = fields[1], fields[0]
			case "bad-name":
				meta["name"] = "url"
			case "reserved":
				meta["name"] = "meta:title"
			case "nul":
				meta["name"] = "meta:bad\x00name"
			case "zero-docs":
				meta["documents"] = 0
			case "too-many":
				meta["documents"] = 3
			case "body-count":
				body["documents"] = 1
			case "body-words":
				body["total_words"] = 3
			case "bad-postings":
				body["postings"].(map[string]any)["kind"] = KindPostings
			case "bad-stats":
				body["query_stats"].(map[string]any)["kind"] = KindQueryStats
			case "missing-stats":
				delete(body, "query_stats")
			case "legacy-postings":
				l["postings"] = body["postings"]
			}
			if _, err := decodeFieldManifest(mustJSON(t, obj)); err == nil {
				t.Fatalf("A-SC029-008 admitted %s", mode)
			}
		})
	}
}
