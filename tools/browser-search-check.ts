// Ordinary client search/fault parity against native-generated expected results.
import { chromium, firefox, webkit } from 'playwright';
const fixture=await Bun.file(Bun.argv[2]).json();
let mode='none';
const files=new Map<string,Uint8Array>(Object.entries(fixture.files).map(([p,b])=>[p,Buffer.from(b as string,'base64')]));
const server=Bun.serve({hostname:'127.0.0.1',port:0,fetch(req){
 const p=new URL(req.url).pathname.slice(1);
 if(p==='control'){mode=new URL(req.url).searchParams.get('mode')||'none';return new Response('ok');}
 if(!p)return new Response('<!doctype html><title>multi-engine search</title>',{headers:{'Content-Type':'text/html'}});
 let b=files.get(p);
 if(!b || (p===fixture.fault && mode==='missing'))return new Response('missing',{status:404,headers:{'Cache-Control':'no-store'}});
 if(p===fixture.fault && mode==='corrupt'){b=Uint8Array.from(b);b[b.length-1]^=1;}
 return new Response(b,{headers:{'Cache-Control':'no-store','Content-Type':p.endsWith('.js')?'text/javascript':p.endsWith('.wasm')?'application/wasm':'application/octet-stream'}});
}});
let failed=false;
try {
 for(const [engine,type]of Object.entries({chromium,firefox,webkit})) {
  let browser;
  try {
   browser=await type.launch({headless:true});const page=await browser.newPage();await page.goto(server.url.href);
   const result=await page.evaluate(async({head,expected,fields})=>{
    const check=(ok:unknown,msg:string)=>{if(!ok)throw Error(msg)};
    const entry=new URL(head.client.path,location.href);
    const mod=await import(entry.href);
    const start=()=>mod.start({headURL:new URL('head.json',location.href).href,head,headText:JSON.stringify(head),assetBase:new URL('.',entry).href});
    const control=async(mode:string)=>{await fetch('/control?mode='+mode)};
    const compare=async(c:any,q:string)=>{
     const r=await c.search(q,{profile:'en'}),want=expected[q];
     check(r.total===want.length&&r.results.length===want.length,q+' total');
     for(let i=0;i<want.length;i++){
      const h=r.results[i];check(h.id===want[i].id&&Math.abs(h.score-want[i].score)<1e-10,q+' id/score');
      check(!('url'in h),q+' eager URL');const d=await h.data();check(d.url===want[i].data.url&&d.title===want[i].data.title,q+' lazy data');
      if(fields){check(JSON.stringify(d.fields)===JSON.stringify(want[i].data.fields),q+' field excerpts/highlights');check(d.fields.every((f:any)=>!c.highlightHTML(f.excerpt,f.highlights).includes('<tag>')),q+' unsafe field markup')}
     }
     return r;
    };
    check(!self.crossOriginIsolated,'unexpected isolation');
    const c=await start();
    try {
     const [a,b]=await Promise.all([compare(c,'heron'),compare(c,'hero*')]);
     check(a.total===5&&b.total===5,'concurrent total');await compare(c,'"heron heron"');
     const before=await c.stats();await compare(c,'heron');const after=await c.stats();check(after.requests===before.requests,'warm fetch');
     const page=await c.search('heron',{profile:'en',page:{offset:1,limit:2}});check(page.total===5&&page.results.length===2,'page total');check(page.results[0].id===expected.heron[1].id,'page order');
     const filter=await c.search('',{profile:'en',filters:[{field:'tag',all:['marsh']}],sort:{field:'rank',descending:true},facets:true,page:{limit:2}});
     check(filter.total===6&&filter.results.length===2,'filter page');
     check(filter.results[0].id===5&&filter.results[1].id===4,'sort');
     check((await filter.results[0].data()).url==='/f.html','filter lazy URL');
     check(c.highlightHTML('<tag>',[{start:0,end:5}])==='<mark>&lt;tag&gt;</mark>','highlight escaping');
    }finally{c.close();}
    for(const mode of ['missing','corrupt']){
     await control(mode);const c=await start();
     try {
      for(const q of ['heron','hero*','"heron heron"']){
       let error:any;try{await c.search(q,{profile:'en'})}catch(e){error=e}
       check(error&&error.code===(mode==='missing'?'fetch':'digest_mismatch'),mode+' '+q+' failure: '+JSON.stringify(error));
      }
      await control('none');await compare(c,'heron');
     }finally{c.close();await control('none')}
    }
    return {userAgent:navigator.userAgent,isolated:self.crossOriginIsolated,checks:'native scores/IDs/lazy URLs, concurrent/warm/page/filter/sort/highlight, late missing/corrupt recovery'};
   },{head:fixture.head,expected:fixture.expected,fields:!!fixture.fields});
   console.log(JSON.stringify({engine,build:fixture.build,ok:true,result}));
  }catch(error){failed=true;console.error(engine+': '+String(error));}
  finally{await browser?.close();mode='none';}
 }
}finally{server.stop(true)}
if(failed)process.exitCode=1;
