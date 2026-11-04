import {expect, test} from 'bun:test';
import {resolve} from 'node:path';
import {checkGateEvents,gateTests} from './gate-execution';
const root=resolve(import.meta.dir,'..');

test('differential gate selects canonical named matching and reviewed browser tests', async()=>{
 const makefile=await Bun.file(resolve(root,'Makefile')).text();
 const native=['TestQueryRankingOracle','TestFieldMatchingAnalysedLanguages','TestFieldMatchingPhrases','TestFieldMatchingIsolatedFields','TestSelectionSorts','TestObjectIndependentCodecGoldens'];
 const browser=['TestMultiEngineSearch','TestMultiEngineFieldSearch','TestMultiEngineReviewed'];
 for(const name of [...native,...browser])expect(makefile).toContain(name);
 expect(makefile).not.toContain('TestFieldMatchingFieldsAndPhrases');
 expect(makefile).toContain('tools/gate-execution.ts');
});

function events(scope:string){
 const out:any[]=[];
 for(const {pkg,names} of gateTests[scope]){
  const Package='gitea.local/rcarmo/tsuri/'+pkg.slice(2);
  out.push({Package,Action:'start'});
  for(const Test of names){out.push({Package,Test,Action:'run'});if(scope==='differential-browser')for(const engine of ['chromium','firefox','webkit'])out.push({Package,Test,Action:'output',Output:JSON.stringify({engine,ok:true})+'\n'});out.push({Package,Test,Action:'pass'})}
  out.push({Package,Action:'pass'});
 }
 return out;
}
const text=(e:any[])=>e.map(e=>JSON.stringify(e)).join('\n')+'\n';
for(const scope of Object.keys(gateTests))test(scope+' rejects missing failed skipped and unordered execution',()=>{
 const good=events(scope);expect(()=>checkGateEvents(scope,text(good))).not.toThrow();
 const testIndex=good.findIndex(e=>e.Action==='run'),packageEnd=good.findIndex(e=>e.Action==='pass'&&!e.Test);
 for(const bad of [[],good.filter((_,i)=>i!==testIndex),good.map((e,i)=>i===testIndex+1?{...e,Action:'skip'}:e),good.map((e,i)=>i===testIndex+1?{...e,Action:'fail'}:e),good.slice(0,packageEnd),[...good,good[0]],good.map((e,i)=>i===testIndex?{...e,Test:'TestAbsent'}:e),[...good.slice(0,testIndex),{...good[testIndex],Action:'pass'},...good.slice(testIndex)],good.map(e=>({...e,Package:'other'}))])expect(()=>checkGateEvents(scope,text(bad))).toThrow();
 if(scope==='differential-browser'){
  expect(()=>checkGateEvents(scope,text(good.filter(e=>!e.Output?.includes('firefox'))))).toThrow();
  const report=good.find(e=>e.Output);expect(()=>checkGateEvents(scope,text([report,...good]))).toThrow();
  const prefixed=good.map(e=>e.Output?{...e,Output:'    multiengine_test.go:110: '+e.Output}:e);expect(()=>checkGateEvents(scope,text(prefixed))).not.toThrow();
  const combined=good.flatMap((e,i)=>e.Output?.includes('chromium')?[{...e,Output:'    multiengine_test.go:110: '+e.Output+good[i+1].Output+good[i+2].Output}]:e.Output?.includes('firefox')||e.Output?.includes('webkit')?[]:[e]);expect(()=>checkGateEvents(scope,text(combined))).not.toThrow();
 }
});

test('CGO-free cross-build disables inherited race instrumentation',async()=>{
 const source=await Bun.file(resolve(root,'tools/cross-build.sh')).text();
 expect(source).toContain('build -race=false');
});
