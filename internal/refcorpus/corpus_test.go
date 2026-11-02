package refcorpus

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The canonical stream is checked separately by tools/refcorpus-digest.ts.
const sliceDigest = "7bab60f2023aaf25536b93be0b462ff880c1847b403b53ef1d3d004640dc8960"

func TestCorpusDigestAndPrefix(t *testing.T) {
	p := R65k()
	p.Pages = 1000
	got, err := Digest(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if got != sliceDigest {
		t.Fatalf("canonical digest: %s; want %s", got, sliceDigest)
	}
	all := Generate(R65k())
	small := Generate(p)
	var prefix []Page
	for page, err := range all {
		if err != nil {
			t.Fatal(err)
		}
		prefix = append(prefix, page)
		if len(prefix) == p.Pages {
			break
		}
	}
	i := 0
	for page, err := range small {
		if err != nil {
			t.Fatal(err)
		}
		if page != prefix[i] {
			t.Fatalf("prefix differs at %d", i)
		}
		i++
	}
}

func TestCorpusWritersAndIndependentHash(t *testing.T) {
	p := R65k()
	p.Pages = 20
	var buf bytes.Buffer
	if err := WriteRecords(context.Background(), &buf, p); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(&buf)
	h := sha256.New()
	g, _ := New(p)
	dir := filepath.Join(t.TempDir(), "site")
	if err := WriteSite(context.Background(), dir, p); err != nil {
		t.Fatal(err)
	}
	for i := range p.Pages {
		var rec Record
		if err := dec.Decode(&rec); err != nil {
			t.Fatal(err)
		}
		page, _ := g.Page(i, Rev{})
		if rec.Upsert == nil || rec.Upsert.Title != "" || rec.Upsert.Key != page.Key || rec.Upsert.URL != page.URL || rec.Upsert.HTML != page.HTML {
			t.Fatalf("record %d differs", i)
		}
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(page.Key)))
		if err != nil || string(b) != page.HTML {
			t.Fatalf("site %d: %v", i, err)
		}
	}
	if err := dec.Decode(new(Record)); err != io.EOF {
		t.Fatalf("trailing record: %v", err)
	}
	// Construct canonical bytes independently with an explicit varint loop.
	h.Reset()
	for i := range p.Pages {
		page, _ := g.Page(i, Rev{})
		for _, s := range []string{page.Key, page.URL, page.Lang, page.HTML} {
			n := uint64(len(s))
			for n >= 128 {
				h.Write([]byte{byte(n) | 128})
				n >>= 7
			}
			h.Write([]byte{byte(n)})
			io.WriteString(h, s)
		}
	}
	want := hex.EncodeToString(h.Sum(nil))
	got, _ := Digest(context.Background(), p)
	if got != want {
		t.Fatalf("independent hash %s != %s", want, got)
	}
	if err := WriteSite(context.Background(), dir, p); err == nil {
		t.Fatal("overwrote non-empty site")
	}
	if err := os.Symlink(dir, dir+"-link"); err == nil {
		if err = WriteSite(context.Background(), dir+"-link", p); err == nil {
			t.Fatal("followed destination symlink")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Digest(ctx, p); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := WriteRecords(context.Background(), failWriter{}, p); err == nil {
		t.Fatal("lost write failure")
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, fmt.Errorf("injected write error") }

func TestMutationsDeterministicAndDoNotReuseIDs(t *testing.T) {
	p := R65k()
	p.Pages = 20
	a, _ := NewMutator(p, 17)
	b, _ := NewMutator(p, 17)
	deleted := map[int]bool{}
	max := p.Pages - 1
	for i := range 300 {
		kind := []string{"body", "meta", "tag", "add", "remove"}[i%5]
		x, err := a.Apply(kind)
		if err != nil {
			t.Fatal(err)
		}
		y, err := b.Apply(kind)
		if err != nil || !reflect.DeepEqual(x, y) {
			t.Fatalf("mutation differs: %+v %+v %v", x, y, err)
		}
		if kind == "remove" {
			deleted[x.Index] = true
		} else if deleted[x.Index] {
			t.Fatal("reused removed index")
		}
		if kind == "add" {
			if x.Index <= max {
				t.Fatal("add reused an index")
			}
			max = x.Index
		}
	}
	before := a.Snapshot()
	if _, err := a.Apply("bad"); err == nil {
		t.Fatal("accepted invalid kind")
	}
	if !reflect.DeepEqual(before, a.Snapshot()) {
		t.Fatal("invalid kind mutated state")
	}
	p.Pages = 1
	c, _ := NewMutator(p, 1)
	c.Apply("remove")
	if _, err := c.Apply("body"); err == nil {
		t.Fatal("edited empty corpus")
	}
	if _, err := c.Apply("add"); err != nil {
		t.Fatal(err)
	}
}
