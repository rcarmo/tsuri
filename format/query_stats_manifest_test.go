package format

import (
	"strings"
	"testing"
)

func TestQueryStatsManifestVersion(t *testing.T) {
	d := Descriptor{Kind: KindDirectory, Digest: strings.Repeat("a", 64), StoredSize: 1, DecodedSize: 1}
	raw := `{"schema":"tsuri-manifest-v4","format":{"major":1,"minor":0},"analyser":"a","ranking":"r","lineage":"l","revision":1,"languages":[{"profile":"en","documents":1,"total_words":1,"postings":` + string(mustJSON(t, d)) + `,"query_values":` + string(mustJSON(t, d)) + `,"fragment_refs":` + string(mustJSON(t, d)) + `,"query_stats":` + string(mustJSON(t, d)) + `}],"documents":{"kind":0,"digest":"","stored_size":0,"decoded_size":0}}`
	var m Manifest
	if err := decodeStrictJSON([]byte(raw), &m); err != nil {
		t.Fatalf("v4 query-only root: %v", err)
	}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	missing := m
	missing.Languages = append([]LanguageRoot(nil), m.Languages...)
	missing.Languages[0].QueryStats = nil
	if err := missing.Validate(); err == nil {
		t.Fatal("v4 accepted missing query stats root")
	}
	bad := m
	bad.Languages = append([]LanguageRoot(nil), m.Languages...)
	wrong := d
	wrong.Kind = KindQueryStats
	bad.Languages[0].QueryStats = &wrong
	if err := bad.Validate(); err == nil {
		t.Fatal("v4 accepted nondirectory query stats root")
	}
	for _, schema := range []string{ManifestSchema, ColumnManifestSchema, HotManifestSchema} {
		m.Schema = schema
		if err := m.Validate(); err == nil {
			t.Fatalf("%s admitted query_stats", schema)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := EncodeJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
