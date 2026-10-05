package search

import (
	"context"
	"fmt"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

// Exercise only public lifecycle calls; private pointers are observations.
func hostCallbackAction(o *Operation, e *Engine, action string) (error, *Operation) {
	switch action {
	case "cancel":
		o.Cancel()
	case "close":
		o.Close()
	case "next":
		_, err := o.Next(context.Background())
		return err, nil
	case "begin":
		return nil, e.BeginFilterValues("en")
	}
	return nil, nil
}

func hostCallbackTerminal(t *testing.T, o *Operation, err, nested error, rejected *Operation, action string) {
	t.Helper()
	code := CodeInconsistent
	var cause error
	if action == "cancel" {
		code, cause = CodeFetch, context.Canceled
	}
	hostError(t, o, err, code, "", cause)
	hostReject(t, o.opt.Now != nil, "terminal operation retained original options callback")
	if action == "next" {
		hostReject(t, nested != err, "nested error %v differs from first error %v", nested, err)
	}
	if action == "begin" {
		hostReject(t, rejected == nil, "callback Begin did not return an operation")
		hostError(t, rejected, err, code, "", cause)
	}
}

func TestHostOpenInitialClockCallbacks(t *testing.T) {
	files, _ := loadingGeneration(t)
	for _, action := range []string{"cancel", "close", "next", "begin"} {
		t.Run(action, func(t *testing.T) {
			var o *Operation
			var nested error
			var rejected *Operation
			calls := 0
			o = BeginOpen(Options{Now: func() time.Time {
				calls++
				nested, rejected = hostCallbackAction(o, o.e, action)
				return time.Unix(100, 0)
			}})
			e := o.e // The unexported opening engine is never published to the caller.
			for i := 0; i < 2; i++ {
				n := hostNeed(t, o)
				hostReject(t, n.Kind != HostMetadata || calls != 0, "early clock/record need")
				if err := o.Supply(context.Background(), n, files[n.Path], nil); err != nil {
					t.Fatal(err)
				}
			}
			s, err := o.Next(context.Background())
			hostReject(t, s != (HostStep{}) || calls != 1, "clock published work: %+v; calls=%d", s, calls)
			hostCallbackTerminal(t, o, err, nested, rejected, action)
			hostClean(t, e)
			hostReject(t, e.activeSnapshot != nil || len(e.cache) != 0 || !e.opened.IsZero(), "opening callback retained owner/cache or assigned opened")
		})
	}
}

func TestHostOpenMetadataSupplyCallbacks(t *testing.T) {
	files, _ := loadingGeneration(t)
	for _, record := range []int{1, 2} {
		for _, action := range []string{"close", "next"} {
			t.Run(fmt.Sprintf("metadata%d/%s", record, action), func(t *testing.T) {
				o := BeginOpen(Options{})
				e := o.e
				n := hostNeed(t, o)
				if record == 2 {
					if err := o.Supply(context.Background(), n, files[n.Path], nil); err != nil {
						t.Fatal(err)
					}
					n = hostNeed(t, o)
				}
				owner := e.activeSnapshot
				hostReject(t, owner == nil || n.Kind != HostMetadata, "missing metadata owner")
				var nested error
				ctx := reviewContext(1, func() { nested, _ = hostCallbackAction(o, e, action) })
				err := o.Supply(ctx, n, files[n.Path], nil)
				hostReject(t, ctx.remaining != 0, "metadata callback not reached")
				hostCallbackTerminal(t, o, err, nested, nil, action)
				hostClean(t, e)
				hostReject(t, owner.live || owner.borrowed != nil || e.activeSnapshot != nil || e.manifest != nil || len(e.cache) != 0, "failed metadata supply committed or retained ownership")
			})
		}
	}
}

func TestHostDataRecordAcceptanceCallbacks(t *testing.T) {
	for _, record := range []int{1, 2} {
		for _, checkpoint := range []int{1, 2} {
			for _, action := range []string{"close", "next", "begin"} {
				t.Run(fmt.Sprintf("record%d/Err%d/%s", record, checkpoint, action), func(t *testing.T) {
					_, f, ref, _ := dataBaseline(t, true) // Real generation-bearing reference.
					e := hostDrive(t, BeginOpen(Options{}), f.Files).Engine
					o := e.BeginData(ref)
					n := hostNeed(t, o)
					if record == 2 {
						if err := o.Supply(context.Background(), n, f.Files[n.Path], nil); err != nil {
							t.Fatal(err)
						}
						n = hostNeed(t, o) // Advance to the next real record, including directory descent.
					}
					hostReject(t, n.Kind != HostRecord || e.request == nil, "missing record transaction")
					before := len(e.cache)
					residents := make(map[string]*cached, before)
					for digest, c := range e.cache {
						residents[digest] = c
					}
					_, admitted := e.cache[n.Descriptor.Digest]
					hostReject(t, admitted, "target record already cached")
					var nested error
					var rejected *Operation
					ctx := reviewContext(checkpoint, func() {
						nested, rejected = hostCallbackAction(o, e, action)
					})
					err := o.Supply(ctx, n, f.Files[n.Path], nil)
					hostReject(t, ctx.remaining != 0, "acceptance checkpoint not reached")
					hostCallbackTerminal(t, o, err, nested, rejected, action)
					hostClean(t, e)
					_, admitted = e.cache[n.Descriptor.Digest]
					hostReject(t, admitted || len(e.cache) != before || e.activeSnapshot != nil || len(f.Requests) != 0, "failed supply admitted records, lost committed phase, retained owner or fetched")
					for digest, c := range residents {
						hostReject(t, e.cache[digest] != c, "failed acceptance replaced committed resident")
					}
					out := hostDrive(t, e.BeginData(ref), f.Files)
					dataWantResult(t, out.Result, ref.DocID, ref.Generation)
					dataWantFragment(t, out.Fragment, ref.DocID)
					hostClean(t, e)
				})
			}
		}
	}
}

// Combined Data has another clock boundary after committing reference resolution.
func TestHostDataSecondRefreshCallbacks(t *testing.T) {
	for _, action := range []string{"cancel", "close", "next", "begin"} {
		t.Run(action, func(t *testing.T) {
			_, f, ref, _ := dataBaseline(t, true)
			e := hostDrive(t, BeginOpen(Options{}), f.Files).Engine
			e.opt.SnapshotLifetime = time.Second
			e.opened = time.Unix(100, 0)
			calls := 0
			var nested error
			var rejected *Operation
			o := e.BeginData(ref)
			e.opt.Now = func() time.Time {
				calls++
				if calls == 2 {
					nested, rejected = hostCallbackAction(o, e, action)
				}
				return time.Unix(100, 0)
			}
			var s HostStep
			var err error
			for i := 0; i < 32; i++ {
				s, err = o.Next(context.Background())
				if err != nil {
					break
				}
				hostReject(t, s.Need == nil || s.Output != nil || s.Done || calls != 1, "unexpected reference step: %+v; calls=%d", s, calls)
				n := hostNeed(t, o)
				if err := o.Supply(context.Background(), n, f.Files[n.Path], nil); err != nil {
					t.Fatal(err)
				}
			}
			hostReject(t, calls != 2 || s != (HostStep{}), "second refresh delivered work: %+v; calls=%d", s, calls)
			hostCallbackTerminal(t, o, err, nested, rejected, action)
			hostClean(t, e)
			hostReject(t, len(e.cache) == 0 || e.activeSnapshot != nil, "second refresh lost reference commit or retained snapshot")
			for _, c := range e.cache {
				hostReject(t, c.pending || (c.desc.Kind != format.KindDirectory && c.desc.Kind != format.KindQueryValues), "second refresh admitted fragment-phase record")
			}
			e.opt.Now = nil
			e.opt.SnapshotLifetime = 0
			hostDrive(t, e.BeginData(ref), f.Files)
			hostClean(t, e)
		})
	}
}
