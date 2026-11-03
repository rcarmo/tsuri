package build

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
)

func savedDocument(t testing.TB, key, url, body string) Document {
	t.Helper()
	e, err := analysis.ExtractHTML(key, []byte(`<html lang="en"><body>`+body+`</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	return Document{SourceKey: key, URL: url, Extraction: e}
}

func savedPlanFixture(t testing.TB) (*state.Store, *Plan) {
	t.Helper()
	s := prepareStore(t)
	p := prepareRequired(t, s, upserts(savedDocument(t, "a", "/a", "heron"), savedDocument(t, "b", "/b", "gull")), prepareOptions())
	commitPrepared(t, s, p)
	options := prepareOptions()
	options.Client = &ClientBundle{Files: []index.AssetFile{{Path: "client/0123456789abcdef/worker.js", Bytes: []byte("independent bytes")}}}
	p = prepareRequired(t, s, upserts(savedDocument(t, "a", "/a", "blue heron")), options)
	return s, p
}

func encodeRequired(t testing.TB, p *Plan) []byte {
	t.Helper()
	raw, err := EncodePlan(p)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// The wire codecs normalise nil/empty root entries, aggregates and quarantine
// rows. Compare all plan fields after independently checking canonical bytes;
// no semantic field, object delta or counter is omitted from the comparison.
func requireSavedPlanEqual(t testing.TB, original, restored *Plan) {
	t.Helper()
	canonical := *original
	pointerBytes, err := state.EncodePointer(original.Pointer)
	if err != nil {
		t.Fatal(err)
	}
	canonical.Pointer, err = state.DecodePointer(pointerBytes, false)
	if err != nil {
		t.Fatal(err)
	}
	stored, descriptor, err := format.Encode(original.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if descriptor != original.ManifestObject.Descriptor || !bytes.Equal(stored, original.ManifestObject.Stored) {
		t.Fatal("original manifest model differs from its canonical object")
	}
	record, err := format.DecodeRecord(stored, descriptor, format.Context{})
	if err != nil {
		t.Fatal(err)
	}
	canonical.Manifest = *record.(*format.Manifest)
	if !reflect.DeepEqual(&canonical, restored) {
		t.Fatal("restored canonical plan differs")
	}
}

func TestSavedPlanRoundTrip(t *testing.T) {
	ctx := context.Background()
	s, p := savedPlanFixture(t)
	before := fileSnapshot(t, s.Dir())
	publicBefore := fileSnapshot(t, s.OutputDir())
	raw := encodeRequired(t, p)
	if bytes.Contains(raw, []byte(`"Stored"`)) || bytes.Contains(raw, []byte(`"source"`)) {
		t.Fatal("saved object bodies or source handles")
	}
	restored, err := DecodePlan(ctx, s, raw)
	if err != nil {
		t.Fatal(err)
	}
	requireSavedPlanEqual(t, p, restored)
	again := encodeRequired(t, restored)
	if !bytes.Equal(raw, again) {
		t.Fatal("non-deterministic plan encoding")
	}
	// Output has an unchanged holder, so the restored source reader is required.
	originalOutput, err := p.Output(ctx, p.ClientFiles)
	if err != nil {
		t.Fatal(err)
	}
	restoredOutput, err := restored.Output(ctx, restored.ClientFiles)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(originalOutput, restoredOutput) {
		t.Fatal("restored complete output differs")
	}
	if !equalSnapshots(before, fileSnapshot(t, s.Dir())) || !equalSnapshots(publicBefore, fileSnapshot(t, s.OutputDir())) {
		t.Fatal("reopening mutated files")
	}
	restored.Public[0].Stored[0] ^= 1
	restored.Changes.Changes[0].Upsert.Extraction.DisplayText = "mutated"
	restored.ClientFiles[0].Bytes[0] ^= 1
	restored.Counters.ObjectsRead["manifest"] = 999
	copy(raw, bytes.Repeat([]byte("x"), len(raw)))
	if !bytes.Equal(again, encodeRequired(t, p)) {
		t.Fatal("restored data aliases original plan")
	}
	reopened, err := DecodePlan(ctx, s, again)
	if err != nil {
		t.Fatal(err)
	}
	requireSavedPlanEqual(t, p, reopened)
}

func TestSavedPlanSnapshots(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"candidate", "parent", "other-store"} {
		t.Run(name, func(t *testing.T) {
			s, p := savedPlanFixture(t)
			raw := encodeRequired(t, p)
			switch name {
			case "candidate":
				prepareRequired(t, s, upserts(savedDocument(t, "a", "/a", "tern")), prepareOptions())
			case "parent":
				commitPrepared(t, s, p)
			case "other-store":
				s = prepareStore(t)
			}
			before := fileSnapshot(t, s.Dir())
			if _, err := DecodePlan(ctx, s, raw); state.CodeOf(err) != state.CodeConflict {
				t.Fatalf("want conflict: %v", err)
			}
			if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
				t.Fatal("failed reopen mutated store")
			}
		})
	}
}

func TestSavedPlanValidation(t *testing.T) {
	ctx := context.Background()
	s, p := savedPlanFixture(t)
	raw := encodeRequired(t, p)
	duplicate := strings.Replace(string(raw), `"schema":"tsuri-plan-2"`, `"schema":"tsuri-plan-2","schema":"tsuri-plan-2"`, 1)
	if duplicate == string(raw) {
		t.Fatal("schema missing")
	}
	for name, bad := range map[string][]byte{
		"empty": nil, "null": []byte("null"), "trailing": append(bytes.Clone(raw), []byte("{}")...),
		"whitespace": append([]byte(" "), raw...), "duplicate": []byte(duplicate),
		"unknown": []byte(strings.Replace(string(raw), `"schema":`, `"surprise":0,"schema":`, 1)),
		"schema":  bytes.Replace(raw, []byte("tsuri-plan-2"), []byte("tsuri-plan-9"), 1),
		"missing": []byte(`{"schema":"tsuri-plan-2"}`),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodePlan(ctx, s, bad); state.CodeOf(err) != "invalid_plan" {
				t.Fatalf("want invalid_plan: %v", err)
			}
		})
	}
	if _, err := DecodePlan(ctx, nil, raw); state.CodeOf(err) != "invalid_plan" {
		t.Fatalf("nil store: %v", err)
	}
	if _, err := EncodePlan(nil); state.CodeOf(err) != "invalid_plan" {
		t.Fatalf("nil plan: %v", err)
	}
	p.DryRun = true
	if _, err := EncodePlan(p); state.CodeOf(err) != "invalid_plan" {
		t.Fatalf("dry run: %v", err)
	}
	p.DryRun = false
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := DecodePlan(cancelled, s, raw); err != context.Canceled {
		t.Fatalf("cancelled: %v", err)
	}
	for _, corrupt := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing-object", true: "corrupt-object"}[corrupt], func(t *testing.T) {
			s, p := savedPlanFixture(t)
			raw := encodeRequired(t, p)
			d := p.Public[len(p.Public)-1].Descriptor
			path := filepath.Join(s.Dir(), "objects", string(d.Digest)+".cbor.gz")
			var err error
			if corrupt {
				err = os.WriteFile(path, []byte("broken"), 0600)
			} else {
				err = os.Remove(path)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodePlan(ctx, s, raw); state.CodeOf(err) != state.CodeCorruptState {
				t.Fatalf("want corrupt_state: %v", err)
			}
		})
	}
}

func TestSavedPlanUnchanged(t *testing.T) {
	ctx := context.Background()
	s, p := savedPlanFixture(t)
	commitPrepared(t, s, p)
	noop := prepareRequired(t, s, ChangeSet{}, prepareOptions())
	restored, err := DecodePlan(ctx, s, encodeRequired(t, noop))
	if err != nil {
		t.Fatal(err)
	}
	requireSavedPlanEqual(t, noop, restored)
}

func FuzzSavedPlanJSON(f *testing.F) {
	s, p := savedPlanFixture(f)
	raw := encodeRequired(f, p)
	f.Add(raw)
	f.Add([]byte(`{"schema":"tsuri-plan-2"}`))
	f.Add([]byte("null"))
	f.Fuzz(func(t *testing.T, b []byte) {
		restored, err := DecodePlan(context.Background(), s, b)
		if err != nil {
			return
		}
		canonical, err := EncodePlan(restored)
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid(canonical) || !bytes.Equal(b, canonical) {
			t.Fatal("accepted non-canonical plan")
		}
	})
}

func TestSavedPlanFirstGeneration(t *testing.T) {
	for _, empty := range []bool{false, true} {
		t.Run(map[bool]string{false: "documents", true: "empty"}[empty], func(t *testing.T) {
			s := prepareStore(t)
			changes := ChangeSet{}
			if !empty {
				changes = upserts(savedDocument(t, "a", "/a", "heron"))
			}
			plan := prepareRequired(t, s, changes, prepareOptions())
			before := fileSnapshot(t, s.Dir())
			restored, err := DecodePlan(context.Background(), s, encodeRequired(t, plan))
			if err != nil {
				t.Fatal(err)
			}
			requireSavedPlanEqual(t, plan, restored)
			if !bytes.Equal(encodeRequired(t, plan), encodeRequired(t, restored)) {
				t.Fatal("first plan encoding differs")
			}
			expected, err := plan.Output(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			actual, err := restored.Output(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(expected, actual) {
				t.Fatal("first plan output differs")
			}
			if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
				t.Fatal("first plan reopening changed files")
			}
		})
	}
}

func TestSavedPlanLimitsAndRequiredPointer(t *testing.T) {
	ctx := context.Background()
	s, p := savedPlanFixture(t)
	if _, err := DecodePlan(ctx, s, make([]byte, MaxPlanJSONSize+1)); state.CodeOf(err) != "invalid_plan" {
		t.Fatalf("oversized JSON: %v", err)
	}
	if _, err := EncodePlan(&Plan{}); state.CodeOf(err) != "invalid_plan" {
		t.Fatalf("empty plan: %v", err)
	}
	var wire savedPlan
	if err := json.Unmarshal(encodeRequired(t, p), &wire); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"null", "{}", `{"schema":"tsuri-state-2"}`} {
		wire.Pointer = json.RawMessage(data)
		raw, err := json.Marshal(wire)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodePlan(ctx, s, raw); state.CodeOf(err) != "invalid_plan" {
			t.Fatalf("invalid pointer %s: %v", data, err)
		}
	}
}
