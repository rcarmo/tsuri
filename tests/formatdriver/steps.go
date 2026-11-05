// Package formatdriver shares the root SC-025 codec assertions.
package formatdriver

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"

	"gitea.local/rcarmo/tsuri/format"
	"github.com/cucumber/godog"
)

type codecCase struct {
	Name       string            `json:"name"`
	File       string            `json:"file"`
	Descriptor format.Descriptor `json:"descriptor"`
	Context    format.Context    `json:"context"`
	Record     json.RawMessage   `json:"record"`
	Code       format.Code       `json:"code"`
	CBORSHA256 string            `json:"cbor_sha256"`
}
type decoded struct {
	record format.Record
	err    error
}
type world struct {
	root  string
	cases []codecCase
	got   map[string]decoded
}

func (w *world) readGoldens(path string) error {
	raw, err := os.ReadFile(filepath.Join(w.root, path))
	if err != nil {
		return err
	}
	var suite struct {
		Format string      `json:"format"`
		Cases  []codecCase `json:"cases"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(&suite); err != nil {
		return err
	}
	var trailing any
	if err = d.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("codec fixture trailing data: %v", err)
	}
	if suite.Format != "tsuri-format-2" || len(suite.Cases) != 95 {
		return fmt.Errorf("codec fixture contract: %s/%d", suite.Format, len(suite.Cases))
	}
	seen := map[string]bool{}
	for _, c := range suite.Cases {
		if c.Name == "" || seen[c.Name] || c.File == "" || filepath.Base(c.File) != c.File || strings.ContainsAny(c.File, "/\\") {
			return fmt.Errorf("invalid codec fixture %q/%q", c.Name, c.File)
		}
		if (c.Code == "") != (len(c.Record) > 0) {
			return fmt.Errorf("codec fixture %s has ambiguous expected outcome", c.Name)
		}
		seen[c.Name] = true
	}
	w.cases = suite.Cases
	w.got = nil
	return nil
}
func (w *world) stored(c codecCase) ([]byte, error) {
	return os.ReadFile(filepath.Join(w.root, "testdata", "fixtures", "format", c.File))
}
func (w *world) decodeAll() error {
	w.got = map[string]decoded{}
	for _, c := range w.cases {
		b, err := w.stored(c)
		if err != nil {
			return err
		}
		r, err := format.DecodeRecord(b, c.Descriptor, c.Context)
		w.got[c.Name] = decoded{r, err}
	}
	return nil
}
func (w *world) find(name string) (codecCase, error) {
	for _, c := range w.cases {
		if c.Name == name {
			return c, nil
		}
	}
	return codecCase{}, fmt.Errorf("missing codec fixture %s", name)
}
func (w *world) valid(name, id string) (format.Record, error) {
	d, ok := w.got[name]
	if !ok || d.err != nil || d.record == nil {
		return nil, fmt.Errorf("%s missing/failed decoded %s: %v", id, name, d.err)
	}
	return d.record, nil
}

// Reviewed object fields are a subset; each array and scalar is exact.
func matches(want, got any) bool {
	switch v := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, x := range v {
			y, present := g[k]
			if !present || !matches(x, y) {
				return false
			}
		}
		return true
	case []any:
		g, ok := got.([]any)
		if !ok || len(v) != len(g) {
			return false
		}
		for i, x := range v {
			if !matches(x, g[i]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(want, got)
	}
}
func (w *world) recordsEqual() error {
	kinds := map[format.Kind]bool{}
	count := 0
	for _, c := range w.cases {
		if c.Code != "" {
			continue
		}
		count++
		r, err := w.valid(c.Name, "A-SC025-001")
		if err != nil {
			return err
		}
		if r.Kind() != c.Descriptor.Kind {
			return fmt.Errorf("A-SC025-001 %s kind", c.Name)
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		var want, got any
		if err = json.Unmarshal(c.Record, &want); err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &got); err != nil {
			return err
		}
		if !matches(want, got) {
			return fmt.Errorf("A-SC025-001 %s differs from reviewed record", c.Name)
		}
		kinds[r.Kind()] = true
	}
	if count == 0 || len(kinds) != 13 {
		return fmt.Errorf("A-SC025-001 incomplete valid kinds: %v", kinds)
	}
	return nil
}
func (w *world) reencodeAll() error {
	count := 0
	for _, c := range w.cases {
		if c.Code != "" {
			continue
		}
		count++
		r, err := w.valid(c.Name, "A-SC025-002")
		if err != nil {
			return err
		}
		raw, err := format.CanonicalCBOR(r)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != c.CBORSHA256 || uint32(len(raw)) != c.Descriptor.DecodedSize {
			return fmt.Errorf("A-SC025-002 %s independent CBOR digest/size", c.Name)
		}
		stored, d, err := format.Encode(r)
		if err != nil {
			return fmt.Errorf("A-SC025-002 %s encode: %w", c.Name, err)
		}
		again, err := format.DecodeRecord(stored, d, c.Context)
		if err != nil {
			return fmt.Errorf("A-SC025-002 %s decode: %w", c.Name, err)
		}
		other, err := format.CanonicalCBOR(again)
		if err != nil || !bytes.Equal(raw, other) {
			return fmt.Errorf("A-SC025-002 %s round trip: %v", c.Name, err)
		}
	}
	if count == 0 {
		return fmt.Errorf("A-SC025-002 no valid cases")
	}
	return nil
}

type occurrence struct {
	Doc, Position        uint32
	Surface              string
	Weight, Origin, Kind uint8
	Variant              bool
}

func expand(postings []format.Posting) []occurrence {
	var out []occurrence
	var doc uint32
	for _, p := range postings {
		doc += p.DocDelta
		for _, r := range p.Runs {
			var pos uint32
			for _, delta := range r.Positions {
				pos += delta
				out = append(out, occurrence{doc, pos, p.Surfaces[r.Surface], r.Weight, r.Flags & 3, (r.Flags >> 2) & 3, r.Flags&16 != 0})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Doc != b.Doc {
			return a.Doc < b.Doc
		}
		if a.Position != b.Position {
			return a.Position < b.Position
		}
		return a.Surface < b.Surface
	})
	return out
}
func (w *world) provenance(table *godog.Table) error {
	r, err := w.valid("posting-chunk", "A-SC025-003")
	if err != nil {
		return err
	}
	chunk, ok := r.(*format.PostingChunk)
	if !ok {
		return fmt.Errorf("A-SC025-003 wrong posting type")
	}
	got := expand(chunk.Postings)
	var rows [][]string
	for _, o := range got {
		rows = append(rows, []string{fmt.Sprint(o.Doc), fmt.Sprint(o.Position), o.Surface, fmt.Sprint(o.Weight), fmt.Sprint(o.Origin), fmt.Sprint(o.Kind), fmt.Sprint(o.Variant)})
	}
	var want [][]string
	for _, row := range table.Rows[1:] {
		var cells []string
		for _, c := range row.Cells {
			cells = append(cells, c.Value)
		}
		want = append(want, cells)
	}
	if len(want) != 5 || !reflect.DeepEqual(want, rows) {
		return fmt.Errorf("A-SC025-003 occurrence coordinates %v, want %v", rows, want)
	}
	return nil
}
func (w *world) flags() error {
	r, err := w.valid("flags", "A-SC025-003")
	if err != nil {
		return err
	}
	leaf, ok := r.(*format.TermLeaf)
	if !ok || len(leaf.Terms) != 1 || leaf.Terms[0].Body.Chunked || len(leaf.Terms[0].Body.Postings) != 1 {
		return fmt.Errorf("A-SC025-003 missing inline flag fixture")
	}
	occurrences := expand(leaf.Terms[0].Body.Postings)
	if len(occurrences) != 2 {
		return fmt.Errorf("A-SC025-003 flag occurrence count")
	}
	a, b := occurrences[0], occurrences[1]
	if a.Doc != 1 || a.Position != 0 || a.Weight != 0 || a.Origin != 0 || a.Kind != 1 || a.Variant || b.Doc != 1 || b.Position != 1 || b.Weight != 24 || b.Origin != 2 || b.Kind != 2 || !b.Variant || a.Surface != "fish" || b.Surface != "fish" {
		return fmt.Errorf("A-SC025-003 inline flag coordinates %+v", occurrences)
	}
	return nil
}
func (w *world) contexts() error {
	c, err := w.find("posting-chunk")
	if err != nil {
		return err
	}
	stored, err := w.stored(c)
	if err != nil {
		return err
	}
	good := format.Context{Analyser: format.Analyser, Profile: "pt", Field: "body", Key: "ma"}
	if r, err := format.DecodeRecord(stored, c.Descriptor, good); err != nil || r == nil {
		return fmt.Errorf("A-SC025-004 own context rejected: %v", err)
	}
	for i := 0; i < 3; i++ {
		bad := good
		switch i {
		case 0:
			bad.Analyser = "other"
		case 1:
			bad.Profile = "en"
		case 2:
			bad.Field = "title"
		}
		if r, err := format.DecodeRecord(stored, c.Descriptor, bad); r != nil || format.CodeOf(err) != format.CodeAnalyser {
			return fmt.Errorf("A-SC025-004 mismatch %d: %T/%v", i, r, err)
		}
	}
	return nil
}
func (w *world) failure(c codecCase, id string, code format.Code) error {
	d, ok := w.got[c.Name]
	if !ok || c.Code != code || d.record != nil || format.CodeOf(d.err) != code {
		return fmt.Errorf("%s %s want %s/no record, got %T/%v", id, c.Name, code, d.record, d.err)
	}
	return nil
}
func (w *world) defects() error {
	count := 0
	for _, c := range w.cases {
		if c.Code == "" {
			continue
		}
		count++
		if err := w.failure(c, "A-SC025-005", c.Code); err != nil {
			return err
		}
	}
	if count < 70 {
		return fmt.Errorf("A-SC025-005 incomplete defective fixture set")
	}
	return nil
}
func (w *world) invalidEncode() error {
	cases := []struct {
		r    format.Record
		code format.Code
	}{
		{nil, format.CodeInvalid}, {(*format.Fragment)(nil), format.CodeInvalid},
		{format.Fragment{URL: "/", Title: string([]byte{255})}, format.CodeMalformed},
		{format.Fragment{URL: "//evil/"}, format.CodeInvalid},
		{format.TermLeaf{Analyser: format.Analyser, Profile: "en", Field: "body"}, format.CodeInvalid},
	}
	for _, c := range cases {
		b, d, err := format.Encode(c.r)
		if format.CodeOf(err) != c.code || b != nil || d != (format.Descriptor{}) {
			return fmt.Errorf("A-SC025-006 %T gave bytes=%d descriptor=%+v error=%v", c.r, len(b), d, err)
		}
	}
	return nil
}
func (w *world) reuse() error {
	c, err := w.find("fragment")
	if err != nil {
		return err
	}
	stored, err := w.stored(c)
	if err != nil {
		return err
	}
	r, err := w.valid(c.Name, "A-SC025-007")
	if err != nil {
		return err
	}
	first, descriptor, err := format.Encode(r)
	if err != nil {
		return err
	}
	saved := bytes.Clone(first)
	failures := 0
	for _, bad := range w.cases {
		if bad.Code == "" {
			continue
		}
		failures++
		b, err := w.stored(bad)
		if err != nil {
			return err
		}
		if got, err := format.DecodeRecord(b, bad.Descriptor, bad.Context); got != nil || format.CodeOf(err) != bad.Code {
			return fmt.Errorf("A-SC025-007 failure changed after reuse: %s/%v", bad.Name, err)
		}
		fresh, err := format.DecodeRecord(stored, c.Descriptor, c.Context)
		if err != nil {
			return fmt.Errorf("A-SC025-007 valid recovery after %s: %w", bad.Name, err)
		}
		f := fresh.(*format.Fragment)
		f.Spans[0].Start = 1
		if r.(*format.Fragment).Spans[0].Start != 0 {
			return fmt.Errorf("A-SC025-007 decoded records alias")
		}
		changed := *r.(*format.Fragment)
		changed.Title = bad.Name
		if _, _, err := format.Encode(changed); err != nil {
			return err
		}
		out, d, err := format.Encode(r)
		if err != nil || d != descriptor || !bytes.Equal(out, saved) || !bytes.Equal(first, saved) {
			return fmt.Errorf("A-SC025-007 encoded output changed: %v", err)
		}
		out[0] ^= 255
	}
	if failures < 70 {
		return fmt.Errorf("A-SC025-007 incomplete failure recovery matrix")
	}
	return nil
}
func (w *world) compactEncoding() error {
	count := 0
	for _, c := range w.cases {
		if c.Code != "" {
			continue
		}
		record, err := w.valid(c.Name, "A-SC025-007")
		if err != nil {
			return err
		}
		encoded, _, err := format.Encode(record)
		if err != nil || len(encoded) != cap(encoded) {
			return fmt.Errorf("A-SC025-007 %s encoded capacity differs: %v", c.Name, err)
		}
		count++
	}
	if count == 0 {
		return fmt.Errorf("A-SC025-007 missing valid codec fixtures")
	}
	return nil
}

func (w *world) concurrent() error {
	c, err := w.find("fragment")
	if err != nil {
		return err
	}
	stored, err := w.stored(c)
	if err != nil {
		return err
	}
	r, err := format.DecodeRecord(stored, c.Descriptor, c.Context)
	if err != nil || r == nil {
		return fmt.Errorf("A-SC025-007 caller input decode: %v", err)
	}
	first, d, err := format.Encode(r)
	if err != nil {
		return err
	}
	saved := bytes.Clone(first)
	bad, err := w.find("gzip-crc")
	if err != nil {
		return err
	}
	badBytes, err := w.stored(bad)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	errors := make(chan error, 8)
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if got, err := format.DecodeRecord(badBytes, bad.Descriptor, bad.Context); got != nil || format.CodeOf(err) != bad.Code {
					errors <- fmt.Errorf("A-SC025-007 concurrent failure: %v", err)
					return
				}
				b, dd, err := format.Encode(r)
				if err != nil || dd != d || !bytes.Equal(b, saved) {
					errors <- fmt.Errorf("A-SC025-007 concurrent encode: %v", err)
					return
				}
				b[0] ^= 255
				fresh, err := format.DecodeRecord(stored, c.Descriptor, c.Context)
				if err != nil {
					errors <- fmt.Errorf("A-SC025-007 concurrent decode: %w", err)
					return
				}
				fresh.(*format.Fragment).Spans[0].Start = 1
			}
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			return err
		}
	}
	if !bytes.Equal(first, saved) || r.(*format.Fragment).Spans[0].Start != 0 {
		return fmt.Errorf("A-SC025-007 concurrent caller ownership")
	}
	clear(stored)
	if r.(*format.Fragment).Text != "Gone fishing 🐟 today" {
		return fmt.Errorf("A-SC025-007 returned record aliases input")
	}
	return nil
}
func (w *world) majors() error {
	count := 0
	for _, c := range w.cases {
		if !strings.HasPrefix(c.Name, "major-") {
			continue
		}
		count++
		if err := w.failure(c, "A-SC025-008", format.CodeUnsupportedMajor); err != nil {
			return err
		}
	}
	if count != 6 {
		return fmt.Errorf("A-SC025-008 missing independent major cases")
	}
	return nil
}
func (w *world) privatePublic() error {
	count := 0
	for _, c := range w.cases {
		if c.Code != "" || !c.Descriptor.Kind.Private() {
			continue
		}
		count++
		b, err := w.stored(c)
		if err != nil {
			return err
		}
		if r, err := format.DecodeRecord(b, c.Descriptor, format.Context{}); r != nil || format.CodeOf(err) != format.CodeDescriptor {
			return fmt.Errorf("A-SC025-009 public private-kind %d: %T/%v", c.Descriptor.Kind, r, err)
		}
	}
	if count != 3 {
		return fmt.Errorf("A-SC025-009 missing private kinds")
	}
	return nil
}
func (w *world) digestWidths() error {
	var names []string
	for _, c := range w.cases {
		if !strings.HasPrefix(c.Name, "digest-length-") {
			continue
		}
		names = append(names, c.Name)
		if err := w.failure(c, "A-SC025-010", format.CodeMalformed); err != nil {
			return err
		}
	}
	sort.Strings(names)
	if !slices.Equal(names, []string{"digest-length-0", "digest-length-31", "digest-length-33"}) {
		return fmt.Errorf("A-SC025-010 incomplete digest widths: %v", names)
	}
	return nil
}

// Initialise registers the same callbacks in root and focused BDD runners.
func Initialise(ctx *godog.ScenarioContext, root string) {
	w := &world{root: root}
	ctx.Step(`^the 95 independent codec cases in "([^"]+)"$`, w.readGoldens)
	ctx.Step(`^I decode every codec case with its descriptor and context$`, w.decodeAll)
	ctx.Step(`^every valid codec case matches its reviewed record across all 13 kinds$`, w.recordsEqual)
	ctx.Step(`^every valid codec case re-encodes to its independent CBOR digest and round-trips$`, w.reencodeAll)
	ctx.Step(`^the posting chunk preserves these handwritten occurrence coordinates:$`, w.provenance)
	ctx.Step(`^inline posting flags preserve compound and variant emoji provenance$`, w.flags)
	ctx.Step(`^analyser profile and field mismatches fail with incompatible_analyser and no record$`, w.contexts)
	ctx.Step(`^every defective codec case returns its reviewed failure code and no record$`, w.defects)
	ctx.Step(`^encoding invalid UTF-8 and reader-invalid records returns no bytes or descriptor$`, w.invalidEncode)
	ctx.Step(`^sequential gzip reuse preserves failures independent records and encoded bytes$`, w.reuse)
	ctx.Step(`^concurrent codec calls retain caller-owned input records and encoded outputs$`, w.concurrent)
	ctx.Step(`^encoded objects retain no unused backing buffer capacity$`, w.compactEncoding)
	ctx.Step(`^every independently encoded other major fails with unsupported_major and no record$`, w.majors)
	ctx.Step(`^all three private kinds fail with descriptor in a public context$`, w.privatePublic)
	ctx.Step(`^digest byte strings of zero 31 and 33 bytes fail with malformed and no record$`, w.digestWidths)
}
