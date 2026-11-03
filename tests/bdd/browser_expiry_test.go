//go:build bdd

package bdd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/internal/rewrite/build"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/publish"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/web"
)

func TestBrowserSnapshotExpiryAfterCollection(t *testing.T) {
	// TestBDD closes its browser before standalone tests run. Own this session
	// explicitly, as the other standalone browser tests do.
	stopBrowser()
	sharedBrowser, sharedBrowserErr = nil, nil
	browserOnce = sync.Once{}
	defer func() { stopBrowser(); sharedBrowser, sharedBrowserErr = nil, nil; browserOnce = sync.Once{} }()
	ctx := context.Background()
	base := t.TempDir()
	store, err := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := client.Files()
	if err != nil {
		t.Fatal(err)
	}
	provenance, err := client.ReadProvenance()
	if err != nil {
		t.Fatal(err)
	}
	bundle := &build.ClientBundle{Entry: "client/" + provenance.BuildID + "/tsuri.js"}
	for _, f := range files {
		bundle.Files = append(bundle.Files, index.AssetFile{Path: "client/" + provenance.BuildID + "/" + f.Name, Bytes: f.Data})
	}
	opts := build.Options{Lineage: "browser-expiry", Client: bundle}
	changesFor := func(body string) []build.Change {
		var changes []build.Change
		for _, key := range []string{"a", "b"} {
			ext, err := analysis.ExtractHTML(key, []byte(`<html lang="en"><body>`+body+`</body></html>`))
			if err != nil {
				t.Fatal(err)
			}
			changes = append(changes, build.Change{Upsert: &build.Document{SourceKey: key, URL: "/" + key, Extraction: ext}})
		}
		return changes
	}
	host, err := publish.NewLocalHost(ctx, store.OutputDir(), publish.LocalHostOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	commit := func(plan *build.Plan, at time.Time) {
		receipt, err := publish.Publish(ctx, store, host, plan, publish.Options{Verify: publish.VerifyCandidate, Now: func() time.Time { return at }})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*receipt) }); err != nil {
			t.Fatal(err)
		}
	}
	first, err := build.Prepare(ctx, store, build.ChangeSet{Changes: changesFor("heron")}, opts)
	if err != nil {
		t.Fatal(err)
	}
	commit(first, time.Now())
	site := &clientSite{out: store.OutputDir()}
	handler := web.Handler(site.out)
	site.srv = httptest.NewServer(site.log.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == harnessPath {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write(harness())
			return
		}
		handler.ServeHTTP(w, r)
	})))
	defer site.close()
	// Freeze both publications to one HTTP date. Revalidation must not reuse
	// the old head when its file modification time has not advanced.
	headPath := filepath.Join(site.out, "head.json")
	headTime := time.Unix(1700000000, 0)
	if err := os.Chtimes(headPath, headTime, headTime); err != nil {
		t.Fatal(err)
	}
	p, err := openPage(site.srv.URL + harnessPath)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	// Instrument only the harness-created worker's clocks. Entry/asset bytes and
	// digest validation are unchanged; no production test hook is shipped.
	err = p.eval(`(() => {
  const NativeBlob=Blob, NativeWorker=Worker;
  window.Blob=class extends NativeBlob {
   constructor(parts,options) {
    if(parts.some(p=>typeof p==='string' && p.includes('globalThis.tsuriFetch'))) {
     parts=["let clockOffset=0;const dateNow=Date.now.bind(Date),perfNow=performance.now.bind(performance);"+
      "Date.now=()=>dateNow()+clockOffset;Object.defineProperty(performance,'now',{value:()=>perfNow()+clockOffset});"+
      "addEventListener('message',ev=>{if(ev.data && ev.data.tsuriClockAdvance){clockOffset+=ev.data.tsuriClockAdvance;ev.stopImmediatePropagation();}});\n",...parts];
    }
    super(parts,options);
   }
  };
  window.Worker=class extends NativeWorker { constructor(...args){super(...args);window.clockWorker=this;} };
 })()`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.eval(`tsuriLoad('/head.json','/client/').then(async()=>{
  const response=await tsuri.search('heron',{profile:'en'});
  if(response.total!==2)throw Error('initial results');
  window.oldResolved=response.results[0];window.oldLazy=response.results[1];
 })`, nil); err != nil {
		t.Fatal(err)
	}
	next, err := build.Prepare(ctx, store, build.ChangeSet{Changes: changesFor("gull")}, opts)
	if err != nil {
		t.Fatal(err)
	}
	changedAt := time.Now().Add(time.Second)
	commit(next, changedAt)
	if err := os.Chtimes(headPath, headTime, headTime); err != nil {
		t.Fatal(err)
	}
	if err := p.eval(`oldResolved.data().then(d=>{if(!d.excerpt.includes('heron'))throw Error('old snapshot was not retained');})`, nil); err != nil {
		t.Fatal(err)
	}
	gc, err := publish.PlanGC(ctx, store, publish.GCOptions{Now: changedAt.Add(14 * time.Minute), Retention: 12 * time.Minute, SnapshotLifetime: 10 * time.Minute, CacheGrace: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err := publish.CollectGarbage(ctx, store, host, gc); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(site.out, first.Pointer.Manifest.Path())); !os.IsNotExist(err) {
		t.Fatalf("old manifest was not collected: %v", err)
	}
	site.log.take()
	// Clock control is ordered before the following ordinary worker request.
	if err := p.eval(`(async()=>{
  clockWorker.postMessage({tsuriClockAdvance:14*60*1000});
  let failure;try{await oldLazy.data();}catch(e){failure=e;}
  if(!failure || failure.code!=='inconsistent')throw Error('lazy expiry: '+JSON.stringify(failure));
  const response=await tsuri.search('heron',{profile:'en'});
  if(response.total!==0)throw Error('expired snapshot still matches');
 })()`, nil); err != nil {
		t.Fatalf("%v; expiry requests: %v", err, site.log.take())
	}
	requests := site.log.take()
	if len(requests) < 2 || requests[0] != "GET /head.json" || !strings.HasPrefix(requests[1], "GET /manifests/") {
		t.Fatalf("expiry did not refresh first: %v", requests)
	}
	for _, request := range requests {
		for _, o := range first.Public {
			if o.Descriptor.Kind == format.KindFragment && request == "GET /"+o.Descriptor.Path() {
				t.Fatalf("stale result fetched a fragment: %v", requests)
			}
		}
	}
}
