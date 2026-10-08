import {chromium} from 'playwright';
const fixture=await Bun.file(Bun.argv[2]).json();
const server=Bun.serve({hostname:'127.0.0.1',port:0,fetch(req){const p=new URL(req.url).pathname.slice(1);if(!p)return new Response('<html><body>EN/PT field-demo acceptance</body></html>',{headers:{'content-type':'text/html'}});const b=fixture.files[p];return b?new Response(Buffer.from(b,'base64'),{headers:{'content-type':p.endsWith('.html')?'text/html':p.endsWith('.js')?'application/javascript':p.endsWith('.wasm')?'application/wasm':'application/octet-stream'}}):new Response('missing',{status:404})}});
const browser=await chromium.launch({headless:true});
try{
 const page=await browser.newPage();await page.goto(`http://127.0.0.1:${server.port}/`);
 await page.goto(`http://127.0.0.1:${server.port}/preview.html`);
 try {await page.waitForFunction(()=>!(document.querySelector('#q') as HTMLInputElement).disabled,undefined,{timeout:15000});} catch(e){console.error(await page.locator('#status').textContent());throw e;}
 await page.fill('#q','heron');await page.locator('#q').press('Enter');await page.waitForFunction(()=>document.querySelectorAll('#results>li').length===5);
 if(await page.locator('#results>li small').first().textContent()!=='title')throw Error('preview title label');
 await page.selectOption('#profile','pt');await page.fill('#q','lagoa');await page.locator('#q').press('Enter');await page.waitForFunction(()=>document.querySelectorAll('#results>li').length===5 && document.querySelector('#results>li small')?.textContent==='meta:description');
 if(!(await page.locator('#results>li>a').first().getAttribute('href'))?.includes('/pt'))throw Error('preview profile link');
 await page.click('#more');await page.waitForFunction(()=>document.querySelectorAll('#results>li').length===6);
 console.log('interactive preview: bootstrap, EN title, PT metadata, links');
 const result=await page.evaluate(async()=>{
  const mod=await import('/tsuri.js');const headText=await (await fetch('/head.json')).text();const c=await mod.start({head:JSON.parse(headText),headText,headURL:new URL('/head.json',location.href).href,assetBase:new URL('/',location.href).href});
  const check=(ok:boolean,message:string)=>{if(!ok)throw Error(message)};
  const checks:string[]=[];
  for(const test of [{profile:'en',title:'heron',meta:'lagoon',body:'fishing',split:'"fishing heron"'},{profile:'pt',title:'garça',meta:'lagoa',body:'pesca',split:'"pesca garça"'}]){
   for(const [word,field] of [[test.title,'title'],[test.meta,'meta:description'],[test.body,'body']]){
    const r=await c.search(word,{profile:test.profile,page:{limit:2}});check(r.total===6&&r.results.length===2,word+' first page');
    const d=await r.results[0].data();check(d.fields.length===1&&d.fields[0].field===field,word+' field label');check(d.fields[0].highlights.length>0,word+' field highlight');check(d.url.startsWith('/'+test.profile),word+' profile URL');
    const next=await c.search(word,{profile:test.profile,page:{offset:2,limit:2}});check(next.results.length===2,word+' next page');check(next.results[0].id!==r.results[0].id,word+' duplicate page');
   }
   const phrase=await c.search(test.split,{profile:test.profile,page:{limit:2}});check(phrase.total===0,'phrase crossed field boundary');
   const filtered=await c.search('',{profile:test.profile,filters:[{field:'tag',any:['water']}],sort:{field:'rank',descending:true},page:{limit:2}});check(filtered.total===6&&filtered.results.length===2,'filter/sort');const d=await filtered.results[0].data();check(d.url==='/'+test.profile+'f.html','descending rank order');
   const excluded=await c.search(test.body,{profile:test.profile,filters:[{field:'tag',none:['water']}],page:{limit:2}});check(excluded.total===0,'exclusion failed');const bodyPhrase=await c.search(test.profile==='en'?'"river fishing"':'"rio pesca"',{profile:test.profile});check(bodyPhrase.total===6,'field-local phrase failed');checks.push(test.profile+': title/meta/body, phrase isolation, filter/sort/exclusion, lazy data, paging');
  }
  c.close();return {checks};
 });console.log(JSON.stringify(result));
}finally{await browser.close();server.stop()}
