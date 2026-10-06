package search

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

// Field schema decoding must not enable a body-only query reader.
func TestFieldReaderAdmissionPending(t *testing.T) {
	d := format.Descriptor{Kind: format.KindDirectory, Digest: strings.Repeat("a", 64), StoredSize: 1, DecodedSize: 1}
	m := format.Manifest{Schema: format.FieldManifestSchema, Format: format.Version{Major: format.Major}, Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion, Lineage: "fields", Revision: 1, Languages: []format.LanguageRoot{{Profile: "en", Documents: 1, TotalWords: 1, QueryStats: &d, QueryValues: &d, FragmentRefs: &d, Fields: []format.FieldRoot{{Name: "body", Documents: 1, TotalWords: 1, Postings: d, QueryStats: d}, {Name: "title", Documents: 1, QueryStats: d}}}}}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := format.EncodeJSON(m)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	ref := format.FileRef{Path: "manifests/fields.json", Digest: hex.EncodeToString(sum[:]), Size: uint32(len(b))}
	got, err := decodeReaderManifest(ref, b)
	if err == nil || got != nil || CodeOf(err) != format.CodeUnsupportedSchema {
		t.Fatalf("body-only reader accepted v5: %+v %v", got, err)
	}
}
