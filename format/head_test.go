package format

import (
	"bytes"
	"reflect"
	"strings"
	"sync"
	"testing"
)

const headVector = `{"schema":"tsuri-head-v1","format_major":2,"manifest":{"path":"manifests/0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.cbor.gz","digest":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","size":123},"client":{"path":"client/0123456789abcdef/tsuri.js","digest":"abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789","size":456}}`

func headFixture() Head {
	return Head{Schema: HeadSchema, FormatMajor: Major, Manifest: FileRef{Path: "manifests/0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.cbor.gz", Digest: Digest("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"), Size: 123}, Client: &FileRef{Path: "client/0123456789abcdef/tsuri.js", Digest: Digest("abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"), Size: 456}}
}

func TestHeadCanonicalVector(t *testing.T) {
	want := headFixture()
	raw, err := EncodeHead(want)
	if err != nil || string(raw) != headVector {
		t.Fatal("head differs from literal vector", string(raw), err)
	}
	head, err := DecodeHead([]byte(headVector))
	if err != nil || !reflect.DeepEqual(head, &want) {
		t.Fatal("decoded head differs", head, err)
	}
	reordered := ` { "client": { "size":456, "digest":"abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789", "path":"client/0123456789abcdef/tsuri.js" }, "manifest": {"size":123,"digest":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","path":"manifests/0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.cbor.gz"}, "format_major":2, "schema":"tsuri-head-v1" } `
	head, err = DecodeHead([]byte(reordered))
	if err != nil || !reflect.DeepEqual(head, &want) {
		t.Fatal("property order changed head", err)
	}
	without := want
	without.Client = nil
	raw, err = EncodeHead(without)
	if err != nil || bytes.Contains(raw, []byte(`"client"`)) {
		t.Fatal("absent client was emitted", err)
	}
	head, err = DecodeHead(raw)
	if err != nil || !reflect.DeepEqual(head, &without) {
		t.Fatal("library head differs", err)
	}
	limit := want
	limit.Manifest.Size = MaxManifestStoredSize
	if raw, err := EncodeHead(limit); err != nil {
		t.Fatal("exact manifest stored limit rejected", err)
	} else if _, err := DecodeHead(raw); err != nil {
		t.Fatal("exact manifest stored limit did not decode", err)
	}
	padded := headVector + strings.Repeat(" ", MaxHeadSize-len(headVector))
	if _, err := DecodeHead([]byte(padded)); err != nil {
		t.Fatal("exactly 4 KiB head rejected", err)
	}
}

func TestHeadRejectsInvalid(t *testing.T) {
	replace := func(old, value string) string { return strings.Replace(headVector, old, value, 1) }
	cases := []struct {
		name, raw string
		code      Code
	}{
		{"oversized", headVector + strings.Repeat(" ", MaxHeadSize), CodeSize},
		{"utf8", replace("tsuri-head-v1", string([]byte{255})), CodeMalformed},
		{"empty", "", CodeMalformed}, {"null", "null", CodeMalformed}, {"array", "[]", CodeMalformed},
		{"schema", replace("tsuri-head-v1", "other"), CodeUnsupportedSchema},
		{"schema-first", strings.Replace(replace("tsuri-head-v1", "other"), `"format_major":2`, `"format_major":2,"x":0`, 1), CodeMalformed},
		{"major", replace(`"format_major":2`, `"format_major":3`), CodeUnsupportedMajor},
		{"schema-before-major", strings.Replace(replace("tsuri-head-v1", "other"), `"format_major":2`, `"format_major":3`, 1), CodeUnsupportedSchema},
		{"major-before-reference", strings.Replace(replace(`"format_major":2`, `"format_major":3`), "manifests/", "objects/", 1), CodeUnsupportedMajor},
		{"nested-shape-before-schema", strings.Replace(replace("tsuri-head-v1", "other"), `"size":123`, `"size":"123"`, 1), CodeMalformed},
		{"negative-major", replace(`"format_major":2`, `"format_major":-1`), CodeMalformed},
		{"fractional-major", replace(`"format_major":2`, `"format_major":2.0`), CodeMalformed},
		{"overflow-major", replace(`"format_major":2`, `"format_major":4294967296`), CodeMalformed},
		{"null-major", replace(`"format_major":2`, `"format_major":null`), CodeMalformed},
		{"missing-major", replace(`"format_major":2,`, ``), CodeMalformed},
		{"unknown", replace(`"format_major":2`, `"format_major":2,"x":1`), CodeMalformed},
		{"duplicate", replace(`"schema":`, `"schema":"tsuri-head-v1","schema":`), CodeMalformed},
		{"escaped-duplicate", replace(`"schema":`, `"\u0073chema":"tsuri-head-v1","schema":`), CodeMalformed},
		{"duplicate-nested", replace(`"size":123`, `"size":123,"size":123`), CodeMalformed},
		{"nested-unknown", replace(`"size":123`, `"size":123,"extra":false`), CodeMalformed},
		{"trailing", headVector + `{}`, CodeMalformed},
		{"missing-size", replace(`,"size":123`, ``), CodeMalformed},
		{"null-size", replace(`"size":123`, `"size":null`), CodeMalformed},
		{"string-size", replace(`"size":123`, `"size":"123"`), CodeMalformed},
		{"overflow-size", replace(`"size":123`, `"size":4294967296`), CodeMalformed},
		{"zero-size", replace(`"size":123`, `"size":0`), CodeInvalid},
		{"manifest-limit", replace(`"size":123`, `"size":1048577`), CodeSize},
		{"digest", replace(`"digest":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`, `"digest":"bad"`), CodeDescriptor},
		{"manifest-path", replace("manifests/", "objects/"), CodeInvalid},
		{"client-path", replace("client/0123456789abcdef/tsuri.js", "client/0123456789ABCDEF/tsuri.js"), CodeInvalid},
		{"client-traversal", replace("client/0123456789abcdef/tsuri.js", "client/../tsuri.js"), CodeInvalid},
		{"null-client", headVector[:strings.Index(headVector, `,"client":`)] + `,"client":null}`, CodeMalformed},
		{"null-manifest", `{"schema":"tsuri-head-v1","format_major":2,"manifest":null}`, CodeMalformed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			head, err := DecodeHead([]byte(tc.raw))
			if head != nil || CodeOf(err) != tc.code {
				t.Fatalf("code %q, want %q; partial=%+v, error=%v", CodeOf(err), tc.code, head, err)
			}
		})
	}
	for _, change := range []func(*Head){
		func(h *Head) { h.Schema = "other" }, func(h *Head) { h.FormatMajor = 3 },
		func(h *Head) { h.Manifest.Size = 0 }, func(h *Head) { h.Manifest.Size = MaxManifestStoredSize + 1 },
		func(h *Head) { h.Manifest.Digest = "bad" }, func(h *Head) { h.Manifest.Path = "objects/other" },
		func(h *Head) { h.Client.Path = "https://foreign/tsuri.js" }, func(h *Head) { h.Client.Digest = "BAD" },
	} {
		head := headFixture()
		change(&head)
		if raw, err := EncodeHead(head); err == nil || raw != nil {
			t.Fatal("invalid head encoded", err)
		}
	}
}

func TestHeadOwnership(t *testing.T) {
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 10 {
				head, err := DecodeHead([]byte(headVector))
				if err != nil || head == nil || head.Client == nil {
					t.Error("missing head", err)
					return
				}
				raw, err := EncodeHead(*head)
				if err != nil || string(raw) != headVector {
					t.Error("concurrent encode differs", err)
					return
				}
				head.Client.Path = "mutation"
				raw[0] ^= 1
			}
		})
	}
	wg.Wait()
}

func FuzzHead(f *testing.F) {
	f.Add([]byte(headVector))
	f.Add([]byte(`{"schema":null}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > MaxHeadSize+1 {
			t.Skip()
		}
		head, err := DecodeHead(raw)
		if err != nil {
			if head != nil || CodeOf(err) == "" {
				t.Fatal("partial head or untyped error", err)
			}
			return
		}
		if head == nil {
			t.Fatal("successful decode omitted head")
		}
		encoded, err := EncodeHead(*head)
		if err != nil {
			t.Fatal(err)
		}
		again, err := DecodeHead(encoded)
		if err != nil || !reflect.DeepEqual(head, again) {
			t.Fatal("head did not round trip", err)
		}
	})
}
