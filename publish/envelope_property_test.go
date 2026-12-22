package publish

import (
	"bytes"
	"context"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func FuzzEnvelopeHead(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	s, base, _, _ := preparedEnvelope(f)
	h, err := format.DecodeHead(base.Head)
	if err != nil {
		f.Fatal(err)
	}
	h.Client = nil
	library, err := format.EncodeHead(*h)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(library)
	f.Add(bytes.Clone(base.Head))
	f.Add([]byte(`{"schema":"tsuri-head-2"}`))
	f.Add([]byte("null"))
	f.Fuzz(func(t *testing.T, head []byte) {
		if len(head) > 65536 {
			return
		}
		p := *base
		p.Head = bytes.Clone(head)
		p.Pointer = base.Pointer
		p.Pointer.HeadTag = envelopeSum(head)
		_, err := checkEnvelope(context.Background(), s, &p)
		if err == nil && !bytes.Equal(head, base.Head) && !bytes.Equal(head, library) {
			t.Fatal("noncanonical or foreign head accepted")
		}
	})
}
