package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func TestStoreOutputDir(t *testing.T) {
	s := freshStore(t)
	if s.OutputDir() != filepath.Join(filepath.Dir(s.Dir()), "public") {
		t.Fatal("output path is not the resolved store configuration")
	}
}

func TestObjectWritesCountInstalledFiles(t *testing.T) {
	s := freshStore(t)
	data, d, err := format.Encode(format.Manifest{Lineage: "work", Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking})
	if err != nil {
		t.Fatal(err)
	}
	var expired *Locked
	err = s.WithLock(ctx, func(tx *Locked) error {
		expired = tx
		writes, e := tx.ObjectWrites()
		if e != nil {
			return e
		}
		if len(writes) != 0 {
			t.Fatal("fresh operation has writes")
		}
		if _, e := os.Stat(filepath.Join(s.Dir(), "objects")); !os.IsNotExist(e) {
			t.Fatal("reading metrics created object directory", e)
		}
		if e := tx.PutObject(data, d); e != nil {
			return e
		}
		writes, e = tx.ObjectWrites()
		if e != nil {
			return e
		}
		if len(writes) != 1 || writes[d.Digest] != d.StoredSize {
			t.Fatal("installed object not metered", writes)
		}
		writes[d.Digest] = 0
		if e := tx.PutObject(data, d); e != nil {
			return e
		}
		writes, e = tx.ObjectWrites()
		if e != nil {
			return e
		}
		if len(writes) != 1 || writes[d.Digest] != d.StoredSize {
			t.Fatal("duplicate write counted or meter snapshot borrows state", writes)
		}
		bad := append([]byte{}, data...)
		bad[0] ^= 1
		if e := tx.PutObject(bad, d); CodeOf(e) != CodeCorruptState {
			t.Fatal("invalid object accepted", e)
		}
		writes, e = tx.ObjectWrites()
		if e != nil {
			return e
		}
		if len(writes) != 1 || writes[d.Digest] != d.StoredSize {
			t.Fatal("failed object changed write counters", writes)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := expired.ObjectWrites(); CodeOf(err) != CodeInvalidPlan {
		t.Fatal("expired write meter remains usable", err)
	}
	err = s.WithLock(ctx, func(tx *Locked) error {
		if e := tx.PutObject(data, d); e != nil {
			return e
		}
		writes, e := tx.ObjectWrites()
		if e != nil {
			return e
		}
		if len(writes) != 0 {
			t.Fatal("existing object was counted as a new write", writes)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestExistingObjectRetrySealsDirectory(t *testing.T) {
	var sealed bool
	var path string
	s := freshStore(t, WithFaultHook(func(event Event) error {
		if event.Operation == "directory-synced" && event.Path == path {
			sealed = true
		}
		return nil
	}))
	data, d, err := format.Encode(format.Manifest{Lineage: "retry", Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking})
	if err != nil {
		t.Fatal(err)
	}
	path = "objects/" + string(d.Digest) + ".cbor.gz"
	if err := s.WithLock(ctx, func(tx *Locked) error { return tx.PutObject(data, d) }); err != nil {
		t.Fatal(err)
	}
	sealed = false
	if err := s.WithLock(ctx, func(tx *Locked) error { return tx.PutObject(data, d) }); err != nil {
		t.Fatal(err)
	}
	if !sealed {
		t.Fatal("retry trusted an existing object without sealing its directory entry")
	}
}

func TestObjectWriteMeterIncludesLinkedFault(t *testing.T) {
	sentinel := errors.New("after link")
	s := freshStore(t, WithFaultHook(func(e Event) error {
		if e.Operation == "linked" {
			return sentinel
		}
		return nil
	}))
	data, d, err := format.Encode(format.Manifest{Lineage: "fault", Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WithLock(ctx, func(tx *Locked) error {
		if err := tx.PutObject(data, d); !errors.Is(err, sentinel) {
			t.Fatal("fault did not follow installation", err)
		}
		writes, err := tx.ObjectWrites()
		if err != nil {
			return err
		}
		if writes[d.Digest] != d.StoredSize {
			t.Fatal("installed object disappeared from metrics after a returned error")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
