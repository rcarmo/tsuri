//go:build bdd

package bdd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

// This source-level UI check uses a mock client, not the WASM acceptance gate.
func TestPreviewLazyPages(t *testing.T) {
	b, err := os.ReadFile("../../client/src/preview.html")
	if err != nil {
		t.Fatal(err)
	}
	mock := `window.reads=[];window.staleResolvers=[]; window.TsuriBootstrap={load:async()=>({profiles:async()=>['en'],highlightHTML:s=>s.replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;').replace('heron','<mark>heron</mark>'),search:async(text)=>({total:12,facets:{},results:Array.from({length:12},(_,id)=>({id,score:1,data:async()=>{window.reads.push(id);if(text==='stale')await new Promise(r=>window.staleResolvers.push(r));if(text==='retry'&&id===5&&!window.failedOnce){window.failedOnce=true;throw Error('detail fault')};return {url:'/page/'+id,title:'Page '+id,excerpt:'body',highlights:[],fields:[{field:'title',excerpt:'heron <tag>',highlights:[{start:0,end:5}]}],subResults:[]}}}))})})};`
	html := strings.Replace(string(b), "/*@BOOTSTRAP*/", mock, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, html)
	}))
	defer srv.Close()
	stopBrowser()
	sharedBrowser, sharedBrowserErr = nil, nil
	browserOnce = sync.Once{}
	defer func() { stopBrowser(); sharedBrowser, sharedBrowserErr = nil, nil; browserOnce = sync.Once{} }()
	p, err := openPage(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	script := `(async()=>{
 const wait=async f=>{for(let i=0;i<200;i++){if(f())return;await new Promise(r=>setTimeout(r,10))}throw Error('UI timeout')};
 const assert=(v,s)=>{if(!v)throw Error(s)};
 const q=document.querySelector('#q'),more=document.querySelector('#more');
 await wait(()=>!q.disabled);
 q.value='heron';q.dispatchEvent(new Event('input'));
 await wait(()=>document.querySelectorAll('#results>li').length===5);
 assert(JSON.stringify(reads)==='[0,1,2,3,4]','initial eager data');
 assert(!more.hidden,'missing load more');
 assert(document.querySelector('#results>li>a').getAttribute('href')==='/page/0','link must use data URL');
 assert(document.querySelector('#results small').textContent==='title'&&document.querySelector('#results mark').textContent==='heron'&&!document.querySelector('#results tag')&&document.querySelector('#results p').textContent==='heron <tag>','field label/highlight/text safety');
 more.click();await wait(()=>document.querySelectorAll('#results>li').length===10);
 assert(reads.length===10,'load-more data count');
 more.click();await wait(()=>document.querySelectorAll('#results>li').length===12);
 assert(reads.length===12&&more.hidden,'last page count');
 q.value='';q.dispatchEvent(new Event('input'));
 await wait(()=>document.querySelectorAll('#results>li').length===0);
 assert(more.hidden&&reads.length===12,'reset loaded data');
 q.value='retry';q.dispatchEvent(new Event('input'));
 await wait(()=>document.querySelectorAll('#results>li').length===5);
 more.click();await wait(()=>document.querySelector('#results').dataset.state==='error');
 assert(document.querySelectorAll('#results>li').length===5&&!more.hidden,'failed batch changed display');
 more.click();await wait(()=>document.querySelectorAll('#results>li').length===10);
 assert(document.querySelectorAll('#results>li>a')[5].getAttribute('href')==='/page/5','retry duplicated batch');
 q.value='stale';q.dispatchEvent(new Event('input'));
 await wait(()=>window.staleResolvers.length===5);
 q.value='heron';q.dispatchEvent(new Event('input'));
 await wait(()=>document.querySelectorAll('#results>li').length===5);
 window.staleResolvers.forEach(r=>r());await new Promise(r=>setTimeout(r,100));
 assert(document.querySelectorAll('#results>li').length===5,'stale batch appended');return true;
 })()`
	if err := p.eval(script, nil); err != nil {
		t.Fatal(err)
	}
}
