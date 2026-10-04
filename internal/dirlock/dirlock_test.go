package dirlock

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMkdirAllAndLock(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b", "c")
	unlock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("lock did not create %s: %v", dir, err)
	}
	done := make(chan struct{})
	go func() {
		u, err := Lock(dir + "/.")
		if err == nil {
			u()
		}
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("a second lock on the same directory did not wait")
	default:
	}
	unlock()
	<-done
}
