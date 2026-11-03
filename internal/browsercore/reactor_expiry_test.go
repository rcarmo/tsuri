package browsercore

import (
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
	"testing"
	"time"
)

func TestReactorExpiryClockInterruption(t *testing.T) {
	files := reactorFixture(t)
	for _, action := range []string{"cancel", "close", "next", "supply"} {
		t.Run(action, func(t *testing.T) {
			var r *Reactor
			armed, fired := false, false
			now := time.Unix(1, 0)
			r = NewReactor(search.Options{SnapshotLifetime: time.Second, Now: func() time.Time {
				if armed {
					fired = true
					switch action {
					case "cancel":
						r.Cancel(r.Handle())
					case "close":
						r.Close(r.Handle())
					case "next":
						if r.Next(r.Handle()) != Misuse {
							t.Fatal("nested next")
						}
					case "supply":
						if r.Supply(r.Handle(), 0, 0, 0, 0, 0) != Misuse {
							t.Fatal("nested supply")
						}
					}
				}
				return now
			}})
			op, s := reactorBegin(t, r, Open, []string{})
			if s != OK {
				t.Fatal(s)
			}
			reactorDrive(t, r, op, files)
			engine := r.engine
			armed = true
			now = now.Add(2 * time.Second)
			op, s = reactorBegin(t, r, QueryKind, []string{"heron", `{"profile":"en"}`})
			if s != OK {
				t.Fatal(s)
			}
			if s = r.Next(op); s != Error {
				t.Fatalf("interrupted expiry returned %d", s)
			}
			first := reactorCopyOutput(t, r)
			if !fired || r.engine != engine {
				t.Fatal("expiry invalidation or pinned engine changed")
			}
			if r.Next(op) != Error || string(reactorCopyOutput(t, r)) != string(first) {
				t.Fatal("first error changed")
			}
			r.Close(op)
		})
	}
}
