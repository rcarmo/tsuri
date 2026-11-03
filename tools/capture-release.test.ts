import {afterEach, expect, test} from 'bun:test';
import {createHash} from 'node:crypto';
import {mkdtemp, rm, mkdir, chmod} from 'node:fs/promises';
import {existsSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {freezeInputs, snapshotInputs} from './release-inputs';

// Synthetic logs exercise capture validation; they are never product evidence.
const scratch = process.env.TSURI_SCRATCH_DIR;
if (!scratch) throw Error('run with make capture-input-test');
const roots: string[] = [];
afterEach(async () => { for (const root of roots.splice(0)) await rm(root, {recursive:true, force:true}); });
const sha = (b: string | Uint8Array) => createHash('sha256').update(b).digest('hex');
const names = ['core.wasm', 'tsuri.js', 'wasm_exec.js', 'worker.js'];
const suites = ['check', 'bdd', 'browser', 'differential', 'fuzz', 'cross-build', 'assets', 'bench-browser'];
function command(args: string[], cwd: string) {
  const p = Bun.spawnSync(args, {cwd});
  if (p.exitCode) throw Error(p.stderr.toString());
  return p.stdout.toString().trim();
}
async function fixture() {
  const root = await mkdtemp(join(scratch!, 'capture-')); roots.push(root);
  const source = join(root, 'source'), work = join(root, 'work'), assets = join(root, 'assets');
  await mkdir(source); await mkdir(assets);
  const write = async (path: string, data: any) => {
    await mkdir(resolve(path, '..'), {recursive:true});
    await Bun.write(path, typeof data === 'string' || data instanceof Uint8Array ? data : JSON.stringify(data, null, 2) + '\n');
  };
  for (const name of ['capture-release.ts', 'assertion-witness.ts', 'release-inputs.ts', 'run-release-gates.ts']) {
    const file = Bun.file(join(import.meta.dir, name));
    if (await file.exists()) await write(join(source, 'tools', name), await file.bytes());
  }
  const assetBytes = Object.fromEntries(names.map(n => [n, new TextEncoder().encode('synthetic ' + n)]));
  const provenance = {
    schema:'tsuri-client-provenance-v3', runtime:'tinygo-wasip1-jspi', go:'go1.27.1', tinygo:'0.44.0', llvm:'22.1.4', binaryen:'wasm-opt version 131 (version_131)', command:['tinygo','build'], optimise_command:['wasm-opt','-O3','--converge'], sources:'a'.repeat(64),
    build_id:sha(names.map(n => n + ' ' + sha(assetBytes[n]) + '\n').join('')).slice(0,16),
    assets:Object.fromEntries(names.map(n => [n, {digest:sha(assetBytes[n]), size:assetBytes[n].length}]))
  };
  for (const n of names) await write(join(assets, n), assetBytes[n]);
  await write(join(assets, 'PROVENANCE.json'), provenance);
  const overlay = join(work, 'runs/release/overlay.json');
  await write(overlay, {Replace:Object.fromEntries(['PROVENANCE.json',...names].map(n => [join(source,'client/dist',n),join(assets,n)]))});
  const inventory = [], catalogue = [], assertions = [], feature = ['Feature: Synthetic capture fixture'];
  for (let i=1;i<=29;i++) {
    const id = 'SC-' + String(i).padStart(3,'0');
    const ids = Array.from({length:i<=7?8:7}, (_,j) => 'A-' + id.replace('-','') + '-' + String(j+1).padStart(3,'0'));
    inventory.push({id, requirements:[], feature:'specs/features/synthetic.feature'});
    catalogue.push({id,assertions:ids});
    assertions.push(...ids.map(id => ({id,review:'Synthetic capture fixture, not acceptance evidence.',bdd:[],native:[],suites:['assets']})));
    feature.push('@'+id, 'Scenario: '+id, ...Array.from({length:i===1?304:1}, ()=>' Then synthetic'));
    await write(join(source,'tests/evidence',id+'.json'), {runs:[]});
  }
  await write(join(source,'specs/features/synthetic.feature'),feature.join('\n')+'\n');
  await write(join(source,'specs/tsuri-traceability-seed.json'),{scenarios:inventory});
  await write(join(source,'specs/tsuri-release-assertions.json'),{scenarios:catalogue});
  await write(join(source,'tests/assertion-execution.json'),{schema:'tsuri-assertion-execution-v1',assertions});
  command(['git','init','-q'],source); command(['git','add','.'],source);
  command(['git','-c','user.name=Synthetic fixture','-c','user.email=fixture@example.invalid','commit','-qm','Synthetic capture fixture'],source);
  const revision = command(['git','rev-parse','HEAD'],source);
  const meta = join(work,'runs/final-'+revision.slice(0,12));
  const frozen = await freezeInputs(await snapshotInputs(source,overlay,assets),meta), identity=frozen.identity;
  const bodies: Record<string,string> = {
    check:'', bdd:'--- PASS: TestFieldDemoBrowser\n60 scenarios (60 passed)\n332 steps (332 passed)\n',
    browser:'7 scenarios (7 passed)\n44 steps (44 passed)\n',
    differential:'--- PASS: TestMultiEngineSearch\n--- PASS: TestMultiEngineFieldSearch\nchromium firefox webkit\n',
    'cross-build':['linux/amd64','linux/arm64','darwin/amd64','darwin/arm64','windows/amd64'].map(t=>'Cross-compiling CLI '+t+' (not platform execution)\n').join(''),
    assets:['run','pass'].map(Action=>JSON.stringify({Action,Package:'gitea.local/rcarmo/tsuri/client',Test:'TestDistIsCurrent'})).join('\n')+'\n',
    fuzz:[['format','FuzzDecodeRecord'],['analysis','FuzzAnalyseText']].map(([scope,target])=>`bash tools/run-harness.sh fuzz-${scope} tests go test ./${scope} -fuzz '^${target}$'\nfuzz: elapsed: 3s, execs: 12\nPASS\nok gitea.local/rcarmo/tsuri/${scope} 3s\n`).join(''),
    'bench-browser':''
  };
  for (const name of suites) {
    const log = join(work,'logs',name+'.txt');
    await write(log, 'revision='+revision+'\nstatus-before:\n'+bodies[name]+'exit_code=0\nstatus-after:\n');
    await write(join(meta,name+'.json'),{revision,revision_before:revision,revision_after:revision,outcome:'passed',log_sha256:sha(await Bun.file(log).bytes()),exit_code:0,running:false,status_before:'',status_after:'',log,command:['make',name],environment:{GOFLAGS:'-overlay='+identity.overlay_path+' -timeout=60m',CGO_ENABLED:'0',PLAYWRIGHT_BROWSERS_PATH:'/synthetic/browsers'},inputs_before:identity,inputs_after:identity});
  }
  await write(join(meta,'complete.json'),{revision,suites});
  const benchmark = {verdict:'pass',runtime:provenance,browser:'SyntheticBrowser/1',cold_first_result:{p95_ms:1},warm:{p95_ms:1},peak_memory_bytes:1};
  await write(join(meta,'browser-report.json'),benchmark);
  await write(join(meta,'runtime-versions.json'),{go:'go version go1.27.1 linux/amd64',playwright_version:'SyntheticBrowser/1'});
  await write(join(meta,'go-json'),'synthetic preservation fixture\n');
  const ordinary = join(root,'ordinary'), hot = join(root,'hot');
  for (const n of ['mixed-query-replay.bundle','mixed-query-replay.patch','logs/mixed-red.txt','logs/mixed-invalid-compilation.txt']) await write(join(ordinary,n),'synthetic\n');
  for (const n of ['hot-only-replay.bundle','hot-only-replay.patch','logs/hot-only-red.txt','logs/hot-only-green.txt']) await write(join(hot,n),'synthetic\n');
  const prior = join(root,'prior');
  for (const n of ['regression-replays.bundle','write-overlay.ts']) await write(join(prior,'tests/release-support',n),'synthetic\n');
  const archive = join(root,'prior.tar'); command(['tar','-cf',archive,'-C',prior,'.'],root);
  const capture = (env: Record<string,string | undefined> = process.env) => Bun.spawnSync(['bun',join(source,'tools/capture-release.ts'),revision,source,work,assets,archive,ordinary,hot],{cwd:source,env});
  const rejected = () => {
    const p = capture(); expect(p.exitCode, p.stderr.toString()).not.toBe(0);
    expect(existsSync(join(meta,'archive/tests/release-report.json'))).toBe(false);
  };
  return {root,source,work,assets,overlay,identity,meta,provenance,benchmark,write,capture,rejected};
}

test('captures matching executed inputs and archives the validated bytes', async () => {
  const f=await fixture(), p=f.capture(); expect(p.exitCode,p.stderr.toString()).toBe(0);
  expect(await Bun.file(join(f.meta,'archive/tests/release-support/release-assets/core.wasm')).text()).toBe('synthetic core.wasm');
  expect(await Bun.file(join(f.meta,'archive/tests/release-support/release-inputs.json')).json()).toEqual(f.identity);
  expect(await Bun.file(join(f.meta,'archive/tests/release-support/release-overlay.json')).text()).toBe(await Bun.file(f.identity.overlay_path).text());
});
test('rejects unsupported or incomplete TinyGo provenance', async () => {
  const f = await fixture();
  const path = join(f.assets, 'PROVENANCE.json');
  const original = await Bun.file(path).json();
  for (const change of [
    {schema:'tsuri-client-provenance-v2'}, {runtime:'go-wasip1-jspi'},
    {tinygo:'0.42.0'}, {go:'go1.26.0'}, {llvm:'21.1.0'},
    {binaryen:'wasm-opt version 130 (version_130)'},
    {optimise_command:[]}, {optimise_command:['']}, {command:[]}
  ]) {
    await Bun.write(path,JSON.stringify({...original,...change}));
    await expect(snapshotInputs(f.source,f.overlay,f.assets)).rejects.toThrow('invalid release provenance');
  }
  const incomplete = {...original}; delete incomplete.binaryen;
  await Bun.write(path,JSON.stringify(incomplete));
  await expect(snapshotInputs(f.source,f.overlay,f.assets)).rejects.toThrow('invalid release input inventory');
});

test('rejects asset mutation after gates', async () => {
  const f=await fixture(); await f.write(join(f.assets,'core.wasm'),'mutated after gates'); f.rejected();
});
test('rejects another internally valid asset set', async () => {
  const f=await fixture(); const b='another valid synthetic wasm'; await f.write(join(f.assets,'core.wasm'),b);
  f.provenance.assets['core.wasm']={digest:sha(b),size:b.length};
  f.provenance.build_id=sha(names.map(n=>n+' '+f.provenance.assets[n].digest+'\n').join('')).slice(0,16);
  await f.write(join(f.assets,'PROVENANCE.json'),f.provenance); f.rejected();
});
test('rejects mismatched provenance digest and build identity', async () => {
  const f=await fixture(); f.provenance.build_id='0'.repeat(16); await f.write(join(f.assets,'PROVENANCE.json'),f.provenance); f.rejected();
});
test('rejects an altered overlay replacement', async () => {
  const f=await fixture(); const overlay=await Bun.file(f.overlay).json(); overlay.Replace[join(f.source,'client/dist/core.wasm')]=join(f.assets,'worker.js');
  await f.write(f.overlay,overlay); f.rejected();
});
test('rejects a benchmark from another client build', async () => {
  const f=await fixture(); f.benchmark.runtime={...f.provenance,build_id:'0'.repeat(16)}; await f.write(join(f.meta,'browser-report.json'),f.benchmark); f.rejected();
});
test('rejects missing and changed per-gate inputs', async () => {
  const f=await fixture(), path=join(f.meta,'bdd.json'), meta=await Bun.file(path).json(); delete meta.inputs_before;
  await f.write(path,meta); f.rejected(); meta.inputs_before=f.identity; meta.inputs_after={...f.identity,overlay_sha256:'0'.repeat(64)};
  await f.write(path,meta); f.rejected();
});
test('rejects an unexecuted source-currentness test', async () => {
  const f=await fixture(); const path=join(f.work,'logs/assets.txt'), log=await Bun.file(path).text();
  await f.write(path,log.split('\n').filter(l=>!l.startsWith('{')).join('\n'));
  const metaPath=join(f.meta,'assets.json'), meta=await Bun.file(metaPath).json();meta.log_sha256=sha(await Bun.file(path).bytes());await f.write(metaPath,meta);f.rejected();
});

async function runnerFixture(realOverlay = false) {
  const f=await fixture(), bin=join(f.root,'bin'); await mkdir(bin);
  await rm(join(f.meta,'go-json'));
  const executable=async (path:string,text:string)=>{await f.write(path,text);await chmod(path,0o755);};
  await executable(join(bin,'go'),'#!/bin/sh\n[ "$1" = version ] || exit 9\necho "go version go1.27.1 linux/amd64"\n');
  await executable(join(bin,'chromium'),'#!/bin/sh\necho "SyntheticBrowser/1"\n');
  await executable(join(bin,'make'),`#!/bin/sh
case "$1" in
 temp-dirs) exit 0;;
 check|bdd|browser|differential|fuzz|cross-build|assets|bench-browser)
  echo "$1" >> '${f.work}/gate-counts'
  if [ "$1" = check ] && [ -f '${f.work}/change-head' ]; then git -C '${f.source}' checkout --detach "$(cat '${f.work}/change-head')"; fi
  if [ "$1" = check ] && [ -f '${f.work}/actual-overlay' ]; then
    printf 'substituted while Go executes' > '${f.assets}/core.wasm'
    GOCACHE='${process.env.GOCACHE}' GOMODCACHE='${process.env.GOMODCACHE}' '${Bun.which('go')}' test -count=1 -v ./... > '${f.work}/real-go.txt' 2>&1
    result=$?
    cp '${f.work}/original-core' '${f.assets}/core.wasm'
    [ "$result" = 0 ] || exit "$result"
  fi
  if [ "$1" = bdd ] && [ -f '${f.work}/fail-bdd' ]; then exit 2; fi
  if [ "$1" = bdd ] && [ -f '${f.work}/mutate-bdd' ]; then
    overlay=\${GOFLAGS%% *}; overlay=\${overlay#-overlay=}
    chmod u+w "$overlay"; printf '\\n' >> "$overlay"
  fi
  echo 'synthetic runner gate';;
 *) exit 9;;
esac
`);
  await f.write(join(f.source,'node_modules/playwright/package.json'),{type:'module',exports:'./index.js'});
  await f.write(join(f.source,'node_modules/playwright/index.js'),'export const chromium={executablePath:()=>'+JSON.stringify(join(bin,'chromium'))+'};\n');
  await f.write(join(f.source,'tools/run-harness.sh'),await Bun.file(join(import.meta.dir,'run-harness.sh')).bytes());
  await f.write(join(f.source,'tools/workpaths.sh'),"#!/bin/sh\nprintf '%s\\n' '"+f.work+"'\n");
  if (realOverlay) {
    await f.write(join(f.source,'go.mod'),'module syntheticcapture\n\ngo 1.27.1\n');
    await f.write(join(f.source,'client/dist/core.wasm'),'synthetic core.wasm');
    await f.write(join(f.source,'overlay_test.go'),`package syntheticcapture
import (
 _ "embed"
 "testing"
)
//go:embed client/dist/core.wasm
var core string
func TestExecutedOverlay(t *testing.T) {
 if core != "synthetic core.wasm" { t.Fatalf("unexpected overlay bytes: %q", core) }
}
`);
    await f.write(join(f.work,'original-core'),'synthetic core.wasm');
    await f.write(join(f.work,'actual-overlay'),'real Go overlay witness\n');
  }
  command(['git','add','.'],f.source);
  command(['git','-c','user.name=Synthetic fixture','-c','user.email=fixture@example.invalid','commit','-qm','Synthetic runner fixture'],f.source);
  const revision=command(['git','rev-parse','HEAD'],f.source), meta=join(f.work,'runs/final-'+revision.slice(0,12));
  const run=()=>Bun.spawnSync(['bun',join(f.source,'tools/run-release-gates.ts'),revision,f.source,f.work,f.assets],{
    cwd:f.source,env:{...process.env,PATH:bin+':'+process.env.PATH,TSURI_TMP_ROOT:f.work},timeout:120000
  });
  const counts=async()=> (await Bun.file(join(f.work,'gate-counts')).text()).trim().split('\n');
  return {...f,meta,revision,run,counts};
}
test('runner preserves completed exact-input gates without rerunning them',async()=>{
  const f=await runnerFixture(); let p=f.run(); expect(p.exitCode,p.stderr.toString()).toBe(0);
  expect(await f.counts()).toEqual(suites);
  p=f.run(); expect(p.exitCode,p.stderr.toString()).toBe(0); expect(await f.counts()).toEqual(suites);
  const frozen=await snapshotInputs(f.source,join(f.meta,'inputs/overlay.json'),join(f.meta,'inputs/assets'));
  for(const n of suites){const m=await Bun.file(join(f.meta,n+'.json')).json();expect(m.inputs_before).toEqual(frozen.identity);expect(m.inputs_after).toEqual(frozen.identity);}
});
test('runner rejects changed inputs before reusing a completed gate',async()=>{
  const f=await runnerFixture();const p=f.run();expect(p.exitCode,p.stderr.toString()).toBe(0);
  const path=join(f.meta,'inputs/overlay.json'), overlay=await Bun.file(path).text();await chmod(path,0o644);await f.write(path,overlay+'\n');
  const retry=f.run();expect(retry.exitCode,retry.stderr.toString()).not.toBe(0);expect(await f.counts()).toEqual(suites);
});
test('runner detects input mutation during a gate and preserves both snapshots',async()=>{
  const f=await runnerFixture();await f.write(join(f.work,'mutate-bdd'),'synthetic mutation\n');
  const p=f.run();expect(p.exitCode,p.stderr.toString()).not.toBe(0);expect(await f.counts()).toEqual(['check','bdd']);
  const m=await Bun.file(join(f.meta,'bdd.json')).json();
  expect(m.exit_code).toBe(0);expect(m.inputs_before.overlay_sha256).not.toBe(m.inputs_after.overlay_sha256);
  expect(m.running).toBe(false);
});
test('runner preserves a failed attempt and does not rerun earlier gates',async()=>{
  const f=await runnerFixture();await f.write(join(f.work,'fail-bdd'),'synthetic failure\n');
  const p=f.run();expect(p.exitCode,p.stderr.toString()).not.toBe(0);expect(await f.counts()).toEqual(['check','bdd']);
  const receipt=await Bun.file(join(f.meta,'bdd.json')).text();
  const retry=f.run();expect(retry.exitCode,retry.stderr.toString()).not.toBe(0);expect(await f.counts()).toEqual(['check','bdd']);
  expect(await Bun.file(join(f.meta,'bdd.json')).text()).toBe(receipt);
});

test('review regression: actual Go consumes private assets during swap and restore',async()=>{
  const f=await runnerFixture(true), p=f.run();
  const observed=await Bun.file(join(f.work,'real-go.txt')).text();
  expect(p.exitCode,observed+'\n'+p.stderr.toString()).toBe(0);
  expect(observed).toContain('--- PASS: TestExecutedOverlay');
  expect(await f.counts()).toEqual(suites);
},120000);
test('review regression: restoring HEAD cannot reuse a revision-mismatched receipt',async()=>{
  const f=await runnerFixture();
  command(['git','-c','user.name=Synthetic fixture','-c','user.email=fixture@example.invalid','commit','--allow-empty','-qm','Other clean HEAD'],f.source);
  const other=command(['git','rev-parse','HEAD'],f.source);
  command(['git','checkout','--detach',f.revision],f.source);
  await f.write(join(f.work,'change-head'),other);
  expect(f.run().exitCode).not.toBe(0);
  command(['git','checkout','--detach',f.revision],f.source);await rm(join(f.work,'change-head'));
  const retry=f.run();expect(retry.exitCode,retry.stderr.toString()).not.toBe(0);
  expect(await f.counts()).toEqual(['check']);
});
test('review regression: capture archives original validated log bytes',async()=>{
  const f=await fixture(), bin=join(f.root,'capture-bin');await mkdir(bin);
  const log=join(f.work,'logs/bdd.txt'), original=await Bun.file(log).text(), git=Bun.which('git');
  const shim=join(bin,'git');
  await f.write(shim,`#!/bin/sh
if [ "$3" = archive ]; then printf 'changed after validation\n' > '${log}'; fi
exec '${git}' "$@"
`);await chmod(shim,0o755);
  const p=f.capture({...process.env,PATH:bin+':'+process.env.PATH});expect(p.exitCode,p.stderr.toString()).toBe(0);
  expect(await Bun.file(log).text()).toBe('changed after validation\n');
  expect(await Bun.file(join(f.meta,'archive/tests/release-support/logs/bdd.txt')).text()).toBe(original);
});
test('review regression: retry retains failed log at its original path',async()=>{
  const f=await runnerFixture();await f.write(join(f.work,'fail-bdd'),'synthetic failure\n');
  expect(f.run().exitCode).not.toBe(0);
  const path=join(f.meta,'bdd.json'), failed=await Bun.file(path).json(), original=await Bun.file(failed.log).text();
  await f.write(join(f.meta,'bdd-attempt-1.json'),failed);await rm(path);await rm(join(f.work,'fail-bdd'));
  const p=f.run();expect(p.exitCode,p.stderr.toString()).toBe(0);
  const retry=await Bun.file(path).json();
  expect(retry.log).not.toBe(failed.log);expect(await Bun.file(failed.log).text()).toBe(original);
});
