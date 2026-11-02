package refcorpus

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"iter"
	"os"
	"path/filepath"
)

// Generate yields the prefix in ascending source-key order. Errors terminate
// iteration; no partially generated page is returned.
func Generate(p Profile) iter.Seq2[Page, error] {
	return func(yield func(Page, error) bool) {
		g, err := New(p)
		if err != nil {
			yield(Page{}, err)
			return
		}
		for i := range p.Pages {
			page, err := g.Page(i, Rev{})
			if !yield(page, err) || err != nil {
				return
			}
		}
	}
}

// Digest hashes the canonical stream: uvarint length then bytes for each
// key, URL, language and HTML field, in that order.
func Digest(ctx context.Context, p Profile) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	h := sha256.New()
	for page, err := range Generate(p) {
		if err != nil {
			return "", err
		}
		if err = ctx.Err(); err != nil {
			return "", err
		}
		hashPage(h, page)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func hashPage(h hash.Hash, p Page) {
	var b [binary.MaxVarintLen64]byte
	for _, s := range []string{p.Key, p.URL, p.Lang, p.HTML} {
		n := binary.PutUvarint(b[:], uint64(len(s)))
		h.Write(b[:n])
		io.WriteString(h, s)
	}
}

// Record is the strict JSONL input accepted by the tsuri CLI.
type Record struct {
	Upsert *Upsert `json:"upsert,omitempty"`
	Remove string  `json:"remove,omitempty"`
}

// Upsert contains caller identity and a complete HTML document.
type Upsert struct {
	Key   string `json:"key"`
	URL   string `json:"url"`
	Title string `json:"title"`
	HTML  string `json:"html"`
}

// WriteRecords streams one complete corpus as CLI upserts.
func WriteRecords(ctx context.Context, w io.Writer, p Profile) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for page, err := range Generate(p) {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = enc.Encode(PageRecord(page)); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// PageRecord wraps one generated page. Title resolution comes from HTML.
func PageRecord(p Page) Record { return Record{Upsert: &Upsert{Key: p.Key, URL: p.URL, HTML: p.HTML}} }

// WriteSite writes a corpus under an empty destination. It never overwrites
// an existing site or follows an existing destination symlink.
func WriteSite(ctx context.Context, dir string, p Profile) error {
	if _, err := New(p); err != nil {
		return err
	}
	if st, err := os.Lstat(dir); err == nil {
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refcorpus: site destination is not a directory")
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(entries) != 0 {
			return fmt.Errorf("refcorpus: site destination is not empty")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for page, err := range Generate(p) {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		dest := filepath.Join(dir, filepath.FromSlash(page.Key))
		if err = os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return err
		}
		if err = os.WriteFile(dest, []byte(page.HTML), 0644); err != nil {
			return err
		}
	}
	return ctx.Err()
}
