import {join} from 'node:path';

export const gateTests:Record<string,{pkg:string;names:string[]}[]>={
 'differential-native':[{pkg:'./search',names:['TestQueryRankingOracle','TestFieldMatchingAnalysedLanguages','TestFieldMatchingPhrases','TestFieldMatchingIsolatedFields','TestSelectionSorts','TestObjectIndependentCodecGoldens']}],
 'differential-browser':[{pkg:'./tests/bdd',names:['TestMultiEngineSearch','TestMultiEngineFieldSearch','TestMultiEngineReviewed']}],
 assets:[{pkg:'./client',names:['TestFilesMatchProvenance','TestDistIsCurrent','TestBootstrapAndPreview','TestCoreHasNoHTTP','TestBootstrapFitsItsLimit']},{pkg:'./internal/clientsrc',names:['TestClientBuildInputs','TestRequireWorkPath']}],
};

export function checkGateEvents(scope:string,raw:string){
 const required=gateTests[scope];if(!required)throw Error('unknown gate '+scope);
 const packages=new Map(required.map(p=>['gitea.local/rcarmo/tsuri/'+p.pkg.slice(2),p.names]));
 const started=new Set<string>(),passed=new Set<string>(),finished=new Set<string>();
 const browserOutput=new Map<string,string>();
 for(const line of raw.split('\n').filter(Boolean)){
  const e=JSON.parse(line),names=packages.get(e.Package);
  if(!names||finished.has(e.Package)||['skip','fail'].includes(e.Action))throw Error(scope+' unexpected, late or rejected event');
  if(e.Test){
   const parent=e.Test.split('/')[0];if(!names.includes(parent))throw Error(scope+' unexpected test '+e.Test);
   const key=e.Package+':'+e.Test;
   if(e.Action==='run'){if(started.has(key)||e.Test.includes('/')&&!started.has(e.Package+':'+parent))throw Error(scope+' unordered run');started.add(key)}
   else if(e.Action==='pass'){if(!started.has(key)||passed.has(key))throw Error(scope+' unordered pass');passed.add(key)}
   else if(e.Action==='output'){
    if((e.Output??'').includes('"engine"')&&(!started.has(e.Package+':'+parent)||passed.has(e.Package+':'+parent)))throw Error('unordered browser report');
    browserOutput.set(parent,(browserOutput.get(parent)??'')+(e.Output??''));
   }else throw Error(scope+' unexpected test action');
  }else if(e.Action==='pass'){
   if(names.some(name=>!passed.has(e.Package+':'+name)))throw Error(scope+' missing required execution');
   for(const key of started)if(key.startsWith(e.Package+':')&&!passed.has(key))throw Error(scope+' unfinished child');
   finished.add(e.Package);
  }else if(!['start','output'].includes(e.Action))throw Error(scope+' unexpected package action');
 }
 if(finished.size!==packages.size)throw Error(scope+' missing package completion');
 if(scope==='differential-browser')for(const name of required[0].names){
  const engines=new Set<string>();
  for(const line of (browserOutput.get(name)??'').split('\n')){
   const m=line.match(/^(?:\s*\w+\.go:\d+:)?\s*(\{"engine":.*\})\s*$/);if(!m)continue;
   const report=JSON.parse(m[1]);if(report.ok!==true||!['chromium','firefox','webkit'].includes(report.engine)||engines.has(report.engine))throw Error('invalid or duplicate browser report');engines.add(report.engine);
  }
  if(engines.size!==3)throw Error('missing three-engine report '+name);
 }
}

export async function runGate(scope:string){
 const required=gateTests[scope];if(!required)throw Error('unknown gate '+scope);
 const dir=process.env.TSURI_SCRATCH_DIR;if(!dir)throw Error('gate requires scoped harness');
 const args=['test',...required.map(p=>p.pkg),'-count=1','-json'];
 if(scope==='differential-browser')args.push('-tags','bdd');
 const regex=Array.from(new Set(required.flatMap(p=>p.names))).join('|');args.push('-run','^('+regex+')$');
 const path=join(dir,scope+'.jsonl'),file=Bun.file(path),out=await file.writer();
 const proc=Bun.spawn([process.env.GO??'go',...args],{stdout:'pipe',stderr:'inherit'});
 for await(const chunk of proc.stdout){out.write(chunk);process.stdout.write(chunk)}
 await out.end();const code=await proc.exited;
 if(code!==0)throw Error(scope+' command exited '+code);
 checkGateEvents(scope,await file.text());
}
if(import.meta.main){await runGate(process.argv[2]??'')}
