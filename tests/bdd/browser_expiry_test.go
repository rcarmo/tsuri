//go:build bdd

package bdd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
)

func TestBrowserSnapshotExpiryAfterCollection(t *testing.T) {
	// TestBDD closes its browser before standalone tests run. Own this session
	// explicitly, as the other standalone browser tests do.
	stopBrowser()
	sharedBrowser, sharedBrowserErr = nil, nil
	browserOnce = sync.Once{}
	defer func() { stopBrowser(); sharedBrowser, sharedBrowserErr = nil, nil; browserOnce = sync.Once{} }()
	ctx := context.Background()
	changes := []build.Change{}
	for _, key := range []string{"a", "b"} {
		c, _, err := htmlChange(key, "/"+key, []byte(`<html lang="en"><body>heron</body></html>`))
		if err != nil {
			t.Fatal(err)
		}
		changes = append(changes, c)
	}
	site, err := publishClientSite(t.TempDir(), "browser-expiry", build.Defaults(state.Options{}), changes)
	if err != nil {
		t.Fatal(err)
	}
	defer site.close()
	// Freeze both publications to one HTTP date. Revalidation must not reuse
	// the old head when its file modification time has not advanced.
	headPath := filepath.Join(site.out, "head.json")
	headTime := time.Unix(1700000000, 0)
	if err := os.Chtimes(headPath, headTime, headTime); err != nil {
		t.Fatal(err)
	}
	old, ok, err := site.store.Published()
	if err != nil || !ok {
		t.Fatalf("initial publication: %v", err)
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
	for i, key := range []string{"a", "b"} {
		c, _, err := htmlChange(key, "/"+key, []byte(`<html lang="en"><body>gull</body></html>`))
		if err != nil {
			t.Fatal(err)
		}
		changes[i] = c
	}
	sink := build.MemorySink{}
	next, err := build.PrepareStore(ctx, site.store, "browser-expiry", state.Options{}, changes, sink)
	if err != nil {
		t.Fatal(err)
	}
	host := &publish.LocalHost{Dir: site.out}
	superseded := time.Now().Add(time.Second)
	receipt, _, err := publish.Publish(ctx, site.store, host, next, sink, publish.Options{Now: func() time.Time { return superseded }})
	if err != nil {
		t.Fatal(err)
	}
	if err := site.store.Commit(receipt); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(headPath, headTime, headTime); err != nil {
		t.Fatal(err)
	}
	if err := p.eval(`oldResolved.data().then(d=>{if(!d.excerpt.includes('heron'))throw Error('old snapshot was not retained');})`, nil); err != nil {
		t.Fatal(err)
	}
	gc, err := publish.PlanGC(site.store, publish.GCOptions{Now: superseded.Add(14 * time.Minute), Retention: 12 * time.Minute, SnapshotLifetime: 10 * time.Minute, CacheGrace: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err := publish.CollectGarbage(ctx, site.store, host, gc); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(site.out, old.Manifest.Path)); !os.IsNotExist(err) {
		t.Fatalf("old manifest was not collected: %v", err)
	}
	site.log.take()
	// Clock control is ordered before the following ordinary worker request.
	if err := p.eval(`(async()=>{
  clockWorker.postMessage({tsuriClockAdvance:14*60*1000});
  let failure;try{await oldLazy.data();}catch(e){failure=e;}
  if(!failure || failure.code!=='stale_result')throw Error('lazy expiry: '+JSON.stringify(failure));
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
		if strings.HasPrefix(request, "GET /fragments/") {
			t.Fatalf("stale result fetched a fragment: %v", requests)
		}
	}
}
