package format

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestDecodeManifestReference(t *testing.T) {
	raw, d, err := Encode(Manifest{Lineage: "manifest-loader", Revision: 1, Analyser: Analyser, Ranking: Ranking})
	if err != nil {
		t.Fatal(err)
	}
	ref := FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}
	m, err := DecodeManifest(ref, raw)
	if err != nil || m == nil || m.Lineage != "manifest-loader" {
		t.Fatalf("manifest=%v err=%v", m, err)
	}
	m.Lineage = "changed"
	again, err := DecodeManifest(ref, raw)
	if err != nil || again.Lineage != "manifest-loader" {
		t.Fatal("returned manifest aliases another call")
	}
	for _, tc := range []struct {
		name string
		ref  FileRef
		raw  []byte
		code Code
	}{
		{"path", FileRef{Path: "objects/" + string(d.Digest) + ".cbor.gz", Digest: d.Digest, Size: d.StoredSize}, raw, CodeInvalid},
		{"size", FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize + 1}, raw, CodeSize},
		{"cap", FileRef{Path: d.Path(), Digest: d.Digest, Size: MaxManifestStoredSize + 1}, raw, CodeSize},
		{"digest", ref, append([]byte{0}, raw[1:]...), CodeDigest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := DecodeManifest(tc.ref, tc.raw)
			if m != nil || CodeOf(err) != tc.code {
				t.Fatalf("manifest=%v err=%v, want %s", m, err, tc.code)
			}
		})
	}
	for _, size := range []uint32{0, MaxDecodedSize + 1} {
		bad := append([]byte(nil), raw...)
		binary.LittleEndian.PutUint32(bad[len(bad)-4:], size)
		sum := Digest(fmt.Sprintf("%x", sha256.Sum256(bad)))
		m, err := DecodeManifest(FileRef{Path: "manifests/" + string(sum) + ".cbor.gz", Digest: sum, Size: uint32(len(bad))}, bad)
		if m != nil || CodeOf(err) != CodeSize {
			t.Fatalf("trailer %d: manifest=%v err=%v", size, m, err)
		}
	}
	fragment, fd, err := Encode(Fragment{DocID: 1, URL: "/one"})
	if err != nil {
		t.Fatal(err)
	}
	m, err = DecodeManifest(FileRef{Path: "manifests/" + string(fd.Digest) + ".cbor.gz", Digest: fd.Digest, Size: fd.StoredSize}, fragment)
	if m != nil || CodeOf(err) != CodeKind {
		t.Fatalf("wrong kind: manifest=%v err=%v", m, err)
	}
}

func TestDecodeManifestIndependentGoldens(t *testing.T) {
	for _, g := range goldens(t) {
		if g.Descriptor.Kind != KindManifest {
			continue
		}
		t.Run(g.Name, func(t *testing.T) {
			m, err := DecodeManifest(FileRef{Path: g.Descriptor.Path(), Digest: g.Descriptor.Digest, Size: g.Descriptor.StoredSize}, fixture(t, g))
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			var want, got any
			if err = json.Unmarshal(g.Record, &want); err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			reviewed(t, want, got, g.Name)
		})
	}
}

func FuzzDecodeManifest(f *testing.F) {
	raw, d, err := Encode(Manifest{Lineage: "manifest-fuzz", Analyser: Analyser, Ranking: Ranking})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(raw)
	f.Fuzz(func(t *testing.T, stored []byte) {
		if len(stored) > MaxManifestStoredSize+1 {
			return
		}
		sum := Digest(fmt.Sprintf("%x", sha256.Sum256(stored)))
		m, err := DecodeManifest(FileRef{Path: "manifests/" + string(sum) + ".cbor.gz", Digest: sum, Size: uint32(len(stored))}, stored)
		if err != nil {
			if m != nil {
				t.Fatal("failed decode returned a manifest")
			}
			return
		}
		if m == nil {
			t.Fatal("successful decode returned nil")
		}
		encoded, descriptor, err := Encode(*m)
		if err != nil {
			t.Fatal(err)
		}
		// Canonical CBOR is required, but gzip headers can differ.
		if _, err = DecodeRecord(encoded, descriptor, Context{}); err != nil {
			t.Fatal(err)
		}
		if sum == d.Digest && m.Lineage != "manifest-fuzz" {
			t.Fatal("seed identity changed")
		}
	})
}

func TestManifestLoaderScenarios(t *testing.T) {
	ran := false
	suite := godog.TestSuite{Name: "manifest-loader", Options: &godog.Options{Format: "progress", Paths: []string{"specs/manifest.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a canonical manifest and its public file reference$`, func() { ran = false })
		s.Step(`^the manifest loader validates stored bytes$`, func() error {
			ran = t.Run("reference", TestDecodeManifestReference)
			if !ran {
				return fmt.Errorf("manifest validation failed")
			}
			return nil
		})
		check := func() error {
			if !ran {
				return fmt.Errorf("manifest assertion not run")
			}
			return nil
		}
		s.Step(`^it accepts the manifest without a decoded size in the head$`, check)
		s.Step(`^wrong paths sizes digests trailers and kinds return typed errors$`, check)
	}}
	if suite.Run() != 0 {
		t.Fatal("manifest scenarios failed")
	}
}
