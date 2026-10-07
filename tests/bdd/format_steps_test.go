//go:build bdd

package bdd

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"github.com/cucumber/godog"
)

const formatGoldens = "testdata/fixtures/format"

type formatCase struct {
	Name            string            `json:"name"`
	File            string            `json:"file"`
	Descriptor      format.Descriptor `json:"descriptor"`
	Code            string            `json:"code"`
	RequireAnalyser []string          `json:"require_analyser"`
	Record          json.RawMessage   `json:"record"`
	CBORSHA256      string            `json:"cbor_sha256"`
}

type decodedCase struct {
	formatCase
	record format.Record
	err    error
}

type formatWorld struct {
	root  string
	cases []formatCase
	got   map[string]decodedCase
}

func (w *formatWorld) readGoldens(path string) error {
	raw, err := os.ReadFile(filepath.Join(w.root, path))
	if err != nil {
		return err
	}
	var set struct{ Cases []formatCase }
	if err := json.Unmarshal(raw, &set); err != nil {
		return err
	}
	if len(set.Cases) == 0 {
		return fmt.Errorf("no format goldens in %s", path)
	}
	w.cases = set.Cases
	return nil
}

func (w *formatWorld) decodeAll() error {
	w.got = map[string]decodedCase{}
	for _, c := range w.cases {
		stored, err := os.ReadFile(filepath.Join(w.root, formatGoldens, c.File))
		if err != nil {
			return err
		}
		r, err := format.DecodeRecord(c.Descriptor, stored)
		w.got[c.Name] = decodedCase{formatCase: c, record: r, err: err}
	}
	return nil
}

// valid returns the goldens with a reviewed record and no expected failure.
func (w *formatWorld) valid() []decodedCase {
	var out []decodedCase
	for _, c := range w.cases {
		if c.Record != nil && c.Code == "" {
			out = append(out, w.got[c.Name])
		}
	}
	return out
}

func (w *formatWorld) decoded(id, name string) (decodedCase, error) {
	c, ok := w.got[name]
	if !ok {
		return c, fmt.Errorf("%s no golden %q", id, name)
	}
	if c.err != nil || c.record == nil {
		return c, fmt.Errorf("%s %s did not decode: %v", id, name, c.err)
	}
	return c, nil
}

func (w *formatWorld) recordsEqual() error {
	var errs []string
	for _, v := range w.valid() {
		c, err := w.decoded("A-SC025-001", v.Name)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		want := format.NewRecord(c.Descriptor.Kind)
		if err := json.Unmarshal(c.Record, want); err != nil {
			return err
		}
		if mustJSON(c.record) != mustJSON(want) {
			errs = append(errs, mismatch("A-SC025-001 "+c.Name+" record", want, c.record).Error())
		}
	}
	return joined(errs)
}

func (w *formatWorld) reencodeAll() error {
	var errs []string
	for _, v := range w.valid() {
		if err := w.reencode(v.Name); err != nil {
			errs = append(errs, err.Error())
		}
	}
	return joined(errs)
}

func (w *formatWorld) reencode(name string) error {
	c, err := w.decoded("A-SC025-002", name)
	if err != nil {
		return err
	}
	stored, d, err := format.Encode(c.record)
	if err != nil {
		return fmt.Errorf("A-SC025-002 %s encode: %w", name, err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(stored))
	if err != nil {
		return err
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(plain); hex.EncodeToString(sum[:]) != c.CBORSHA256 {
		return fmt.Errorf("A-SC025-002 %s re-encoded CBOR %x differs from reviewed %s", name, sum, c.CBORSHA256)
	}
	if d.DecodedSize != c.Descriptor.DecodedSize {
		return fmt.Errorf("A-SC025-002 %s decoded size %d, reviewed %d", name, d.DecodedSize, c.Descriptor.DecodedSize)
	}
	again, err := format.DecodeRecord(d, stored)
	if err != nil {
		return fmt.Errorf("A-SC025-002 %s re-encoded object: %w", name, err)
	}
	if mustJSON(again) != mustJSON(c.record) {
		return fmt.Errorf("A-SC025-002 %s re-encoded object decodes to a different record", name)
	}
	return nil
}

func joined(errs []string) error {
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(errs, "\n"))
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func (w *formatWorld) term(name, key string) (format.TermPostings, error) {
	c, err := w.decoded("A-SC025-003", name)
	if err != nil {
		return format.TermPostings{}, err
	}
	leaf, ok := c.record.(*format.PostingsLeaf)
	if !ok {
		return format.TermPostings{}, fmt.Errorf("A-SC025-003 %s is not a postings leaf", name)
	}
	for _, t := range leaf.Terms {
		if t.Key == key {
			return t, nil
		}
	}
	return format.TermPostings{}, fmt.Errorf("A-SC025-003 %s has no key %q", name, key)
}

// rows returns a table's body rows as strings.
func rows(table *godog.Table) [][]string {
	var out [][]string
	for _, row := range table.Rows[1:] {
		c := make([]string, len(row.Cells))
		for i, cell := range row.Cells {
			c[i] = cell.Value
		}
		out = append(out, c)
	}
	return out
}

func (w *formatWorld) occurrencesAre(key, name string, table *godog.Table) error {
	t, err := w.term(name, key)
	if err != nil {
		return err
	}
	var want []format.Occurrence
	for _, c := range rows(table) {
		n := func(i int) uint64 { v, _ := strconv.ParseUint(c[i], 10, 32); return v }
		want = append(want, format.Occurrence{
			DocID: uint32(n(0)), Position: uint32(n(1)), Surface: c[2], Weight: uint8(n(3)),
			Origin: uint8(n(4)), Kind: uint8(n(5)), Variant: c[6] == "true",
		})
	}
	if got := t.Occurrences(); mustJSON(got) != mustJSON(want) {
		return mismatch(fmt.Sprintf("A-SC025-003 occurrences of %q", key), want, got)
	}
	return nil
}

func (w *formatWorld) distinctPositions(keys, name string, doc int, positions string) error {
	var all []format.Occurrence
	for _, k := range strings.Fields(keys) {
		t, err := w.term(name, k)
		if err != nil {
			return err
		}
		all = append(all, t.Occurrences()...)
	}
	var got []string
	for _, o := range format.Distinct(all) {
		if int(o.DocID) == doc {
			got = append(got, strconv.Itoa(int(o.Position)))
		}
	}
	if strings.Join(got, " ") != positions {
		return fmt.Errorf("A-SC025-003 distinct positions %q, want %q", strings.Join(got, " "), positions)
	}
	return nil
}

func (w *formatWorld) sharedPosition(text, lang, key string, pos int, surfaces string) error {
	html := fmt.Sprintf(`<html lang="%s"><body><p>%s</p></body></html>`, lang, text)
	e, err := analysis.ExtractHTML("shared", []byte(html))
	if err != nil {
		return err
	}
	a := analysis.AnalyseDocument(e)
	terms, err := index.Postings([]index.Analysed{{ID: 1, Analysis: a}})
	if err != nil {
		return fmt.Errorf("A-SC025-003 postings: %w", err)
	}
	stored, d, err := format.Encode(&format.PostingsLeaf{Analyser: a.Version, Profile: a.Profile, Terms: terms})
	if err != nil {
		return fmt.Errorf("A-SC025-003 encode %q: %w", text, err)
	}
	r, err := format.DecodeRecord(d, stored)
	if err != nil {
		return fmt.Errorf("A-SC025-003 decode %q: %w", text, err)
	}
	for _, t := range r.(*format.PostingsLeaf).Terms {
		if t.Key != key {
			continue
		}
		var got []string
		for _, o := range t.Occurrences() {
			if int(o.Position) == pos {
				got = append(got, o.Surface)
			}
		}
		if strings.Join(got, " ") != surfaces {
			return fmt.Errorf("A-SC025-003 key %q position %d surfaces %q, want %q", key, pos, strings.Join(got, " "), surfaces)
		}
		if n := len(format.Distinct(t.Occurrences())); n != 1 {
			return fmt.Errorf("A-SC025-003 key %q has %d distinct occurrences, want 1", key, n)
		}
		return nil
	}
	return fmt.Errorf("A-SC025-003 no key %q", key)
}

func (w *formatWorld) analyserRejected(name, version, profile, code string) error {
	c, err := w.decoded("A-SC025-004", name)
	if err != nil {
		return err
	}
	leaf, ok := c.record.(*format.PostingsLeaf)
	if !ok {
		return fmt.Errorf("A-SC025-004 %s is not a postings leaf", name)
	}
	if err := leaf.RequireAnalyser(version, profile); string(format.CodeOf(err)) != code || c.Code != code {
		return fmt.Errorf("A-SC025-004 analyser check gave %v, want %s", err, code)
	}
	if err := leaf.RequireAnalyser(leaf.Analyser, leaf.Profile); err != nil {
		return fmt.Errorf("A-SC025-004 own analyser rejected: %w", err)
	}
	return nil
}

func (w *formatWorld) defectsFail(table *godog.Table) error {
	listed := map[string]bool{}
	var errs []string
	for _, c := range rows(table) {
		name, code := c[0], c[1]
		listed[name] = true
		got, ok := w.got[name]
		switch {
		case !ok:
			errs = append(errs, fmt.Sprintf("A-SC025-005 no golden %q", name))
		case got.record != nil:
			errs = append(errs, fmt.Sprintf("A-SC025-005 %s returned a record", name))
		case string(format.CodeOf(got.err)) != code || got.Code != code:
			errs = append(errs, fmt.Sprintf("A-SC025-005 %s failed with %q (%v), want %q", name, format.CodeOf(got.err), got.err, code))
		}
	}
	for _, c := range w.cases {
		if c.Record == nil && !listed[c.Name] {
			errs = append(errs, fmt.Sprintf("A-SC025-005 defective golden %q is not listed", c.Name))
		}
	}
	return joined(errs)
}

func (w *formatWorld) rejectsInvalidText(code string) error {
	_, _, err := format.Encode(&format.Fragment{URL: "/safe", Title: string([]byte{255})})
	if string(format.CodeOf(err)) != code {
		return fmt.Errorf("A-SC025-006: invalid UTF-8 encoded with %v, want %s", err, code)
	}
	return nil
}

func (w *formatWorld) postingsRootCodec() error {
	const id = "A-SC025-008"
	// Literal reviewed CBOR envelope; gzip is transport, not the byte oracle.
	raw := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 1, 0, 9,
		0x85, 0x61, 'a', 0x62, 'e', 'n', 0x63, 'r', 'u', 'n', 2,
		0x84, 2, 0x78, 0x40}
	raw = append(raw, []byte(strings.Repeat("0", 64))...)
	raw = append(raw, 0x18, 100, 0x18, 200)
	store := func(payload []byte) (format.Descriptor, []byte, error) {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		if _, err := zw.Write(payload); err != nil {
			return format.Descriptor{}, nil, err
		}
		if err := zw.Close(); err != nil {
			return format.Descriptor{}, nil, err
		}
		stored := buf.Bytes()
		sum := sha256.Sum256(stored)
		return format.Descriptor{Kind: format.KindPostingsRoot, Digest: hex.EncodeToString(sum[:]), StoredSize: uint32(len(stored)), DecodedSize: uint32(len(payload))}, stored, nil
	}
	d, stored, err := store(raw)
	if err != nil {
		return fmt.Errorf("%s fixture: %w", id, err)
	}
	r, err := format.DecodeRecord(d, stored)
	if err != nil {
		return fmt.Errorf("%s independent decode: %w", id, err)
	}
	want := &format.PostingsRoot{Analyser: "a", Profile: "en", Key: "run", DF: 2,
		Blocks: format.PostingsDirectory{Kind: format.KindDirectory, Digest: strings.Repeat("0", 64), StoredSize: 100, DecodedSize: 200}}
	if mustJSON(r) != mustJSON(want) {
		return mismatch(id+" record", want, r)
	}
	encoded, _, err := format.Encode(want)
	if err != nil {
		return fmt.Errorf("%s encode: %w", id, err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	plain, readErr := io.ReadAll(zr)
	closeErr := zr.Close()
	if readErr != nil || closeErr != nil || !bytes.Equal(plain, raw) {
		return fmt.Errorf("%s encoded envelope differs: read %v, close %v", id, readErr, closeErr)
	}
	zero := bytes.Clone(raw)
	zero[20] = 0
	d, stored, err = store(zero)
	if err != nil {
		return err
	}
	if r, err := format.DecodeRecord(d, stored); r != nil || format.CodeOf(err) != format.CodeInvalid {
		return fmt.Errorf("%s zero DF returned %T, %v", id, r, err)
	}
	if err := want.RequireAnalyser("other", "en"); format.CodeOf(err) != format.CodeAnalyser {
		return fmt.Errorf("%s analyser mismatch: %v", id, err)
	}
	return nil
}

func initializeFormatSteps(ctx *godog.ScenarioContext, root string) {
	w := &formatWorld{root: root}
	ctx.Step(`^the format goldens "([^"]+)"$`, w.readGoldens)
	ctx.Step(`^the exact-key postings root matches its independent envelope and rejects zero document frequency$`, w.postingsRootCodec)
	ctx.Step(`^I decode each golden with its descriptor$`, w.decodeAll)
	ctx.Step(`^gzip writer reuse preserves canonical bytes and independent encoded outputs$`, func() error {
		record := &format.Fragment{DocID: 1, URL: "/a", Title: "heron", Text: "heron"}
		first, d, err := format.Encode(record)
		if err != nil {
			return err
		}
		saved := append([]byte(nil), first...)
		for i := 0; i < 12; i++ {
			other := *record
			other.Title = fmt.Sprintf("title%d", i)
			if _, _, err := format.Encode(&other); err != nil {
				return err
			}
		}
		again, other, err := format.Encode(record)
		if err != nil {
			return err
		}
		if d != other || !bytes.Equal(first, saved) || !bytes.Equal(first, again) {
			return fmt.Errorf("A-SC025-009 gzip reuse changed bytes or retained output")
		}
		return nil
	})
	ctx.Step(`^each valid golden decodes to its reviewed record$`, w.recordsEqual)
	ctx.Step(`^each valid golden re-encodes to its reviewed CBOR bytes and decodes again$`, w.reencodeAll)
	ctx.Step(`^the occurrences of key "([^"]+)" in "([^"]+)" are:$`, w.occurrencesAre)
	ctx.Step(`^the distinct occurrences of keys "([^"]+)" in "([^"]+)" document (\d+) are at positions "([^"]+)"$`, w.distinctPositions)
	ctx.Step(`^analysing "([^"]+)" as "([^"]+)" and encoding its postings keeps key "([^"]+)" at position (\d+) with surfaces "([^"]+)" as one distinct occurrence$`, w.sharedPosition)
	ctx.Step(`^"([^"]+)" is rejected for analyser "([^"]+)" and profile "([^"]+)" with code "([^"]+)"$`, w.analyserRejected)
	ctx.Step(`^each defective golden fails with its code and returns no record:$`, w.defectsFail)
	ctx.Step(`^encoding invalid UTF-8 in a fragment title fails with code "([^"]+)"$`, w.rejectsInvalidText)
}
