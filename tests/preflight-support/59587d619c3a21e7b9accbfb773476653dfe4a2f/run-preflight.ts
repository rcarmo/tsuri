import {join} from 'node:path';
import {randomUUID, createHash} from 'node:crypto';
import {mkdir, chmod} from 'node:fs/promises';
import {openSync, closeSync, appendFileSync, existsSync} from 'node:fs';
// Derived from 59587d6 tools/run-release-gates.ts. This is NOT a final gate run.
// Only check excludes the known-stale repository receipt test; receipts refresh later.

const [revision, source, work, assets] = Bun.argv.slice(2);
if (!/^[a-f0-9]{40}$/.test(revision ?? '') || ![source,work,assets].every(p => p?.startsWith('/') && !/\s/.test(p))) throw Error('supply revision and absolute whitespace-free source, work and asset paths');
const {releaseSuites, snapshotInputs, freezeInputs, validateGateInputs, sameInputs} = await import(join(source,'tools/release-inputs.ts'));
const excludedTest = '^TestRepositoryEvidence$';
const run = (args: string[]) => {
  const p = Bun.spawnSync(args, {cwd:source});
  if (p.exitCode) throw Error(p.stderr.toString());
  return p.stdout.toString().trim();
};
if (run(['sh','tools/workpaths.sh',source]) !== work) throw Error('work must be the source resolver root');
if (process.env.TSURI_HARNESS !== 'preflight') {
  const child = Bun.spawn(['bash','tools/run-harness.sh','preflight','tests','bun',import.meta.path,revision,source,work,assets], {
    cwd:source, env:{...process.env, TSURI_TMP_ROOT:work, TSURI_HARNESS_EXCLUSIVE:'1'}, stdout:'inherit', stderr:'inherit'
  });
  process.exit(await child.exited);
}
const assertClean = () => {
  if (run(['git','rev-parse','HEAD']) !== revision || run(['git','status','--porcelain'])) throw Error('release source identity changed');
};
assertClean();
run(['make','temp-dirs']);
const metaDir = join(work,'runs/preflight-'+revision.slice(0,12)), logDir = join(work,'logs/preflight-'+revision.slice(0,12));
await mkdir(metaDir,{recursive:true}); await mkdir(logDir,{recursive:true});
const candidate = await snapshotInputs(source,join(work,'runs/release/overlay.json'),assets);
const initial = await freezeInputs(candidate,metaDir);
const overlay = initial.identity.overlay_path, executionAssets = initial.identity.asset_dir;
const go = Bun.which('go'); if (!go) throw Error('Go toolchain missing');
const wrapper = join(metaDir,'go-json');
const wrapperText = '#!/bin/sh\nif [ "$1" = test ]; then\n shift\n exec ' + "'"+go.replaceAll("'", "'\\''")+"'" + ' test -json -count=1 "$@"\nfi\nexec ' + "'"+go.replaceAll("'", "'\\''")+"'" + ' "$@"\n';
if (await Bun.file(wrapper).exists() && await Bun.file(wrapper).text() !== wrapperText) throw Error('existing Go JSON wrapper differs; investigate before replacing it');
await Bun.write(wrapper,wrapperText); await chmod(wrapper,0o755);
const skipWrapper = join(metaDir,'go-json-excluding-stale-receipt');
const skipText = wrapperText.replace(' test -json -count=1 ', ' test -json -count=1 -skip '+excludedTest+' ');
if (skipText === wrapperText) throw Error('missing preflight wrapper insertion point');
if (await Bun.file(skipWrapper).exists() && await Bun.file(skipWrapper).text() !== skipText) throw Error('existing preflight wrapper differs');
await Bun.write(skipWrapper,skipText); await chmod(skipWrapper,0o755);
const environment = {
  ...process.env, TSURI_HARNESS_EXCLUSIVE:'0', CGO_ENABLED:'0', GOFLAGS:'-overlay='+overlay+' -timeout=60m',
  PLAYWRIGHT_BROWSERS_PATH:process.env.PLAYWRIGHT_BROWSERS_PATH || (existsSync('/workspace/bin/pw-browsers') ? '/workspace/bin/pw-browsers' : join(work,'cache/playwright')),
  GOCACHE:join(work,'cache/go-build'), GOMODCACHE:join(work,'cache/go-mod'),
  XDG_CACHE_HOME:join(work,'cache/xdg'), BUN_INSTALL_CACHE_DIR:join(work,'cache/bun')
};
const versionsPath = join(metaDir,'runtime-versions.json');
// Record actual executables once; a resumed run must retain their identities.
process.env.PLAYWRIGHT_BROWSERS_PATH = environment.PLAYWRIGHT_BROWSERS_PATH;
const {chromium} = await import('playwright');
const browserPath = chromium.executablePath();
const goVersion = Bun.spawnSync([go,'version'],{env:environment});
const browserVersion = Bun.spawnSync([browserPath,'--version'],{env:environment});
if (goVersion.exitCode || browserVersion.exitCode) throw Error('runtime version observation failed');
const versions = {go:goVersion.stdout.toString().trim(),go_executable:go,playwright_executable:browserPath,playwright_version:browserVersion.stdout.toString().trim()};
if (await Bun.file(versionsPath).exists() && !sameInputs(await Bun.file(versionsPath).json(),versions)) throw Error('runtime identities changed; preserve previous gates and investigate');
await Bun.write(versionsPath,JSON.stringify(versions,null,2)+'\n');
for (const name of releaseSuites) {
  assertClean();
  const before = await snapshotInputs(source,overlay,executionAssets);
  if (!sameInputs(before.identity,initial.identity)) throw Error('release inputs changed between gates');
  const metaPath = join(metaDir,name+'.json');
  if (await Bun.file(metaPath).exists()) {
    const prior = await Bun.file(metaPath).json();
    validateGateInputs(before,prior);
    if (prior.phase !== 'preflight' || JSON.stringify(prior.exclusions) !== JSON.stringify(name==='check'?[excludedTest]:[])) throw Error('preflight exclusion record differs');
    const raw = await Bun.file(prior.log).bytes(), log = new TextDecoder().decode(raw);
    if (prior.revision !== revision || prior.running || prior.exit_code !== 0 || prior.status_before !== '' || prior.status_after !== '' || prior.log_sha256 !== createHash('sha256').update(raw).digest('hex') || !log.startsWith('revision='+revision+'\nstatus-before:\n') || !log.endsWith('exit_code=0\nstatus-after:\n')) throw Error('prior gate failed or incomplete; investigate without overwriting: '+name);
    console.log('Preserving completed exact-input gate:',name); continue;
  }
  const args = ['make',name,...(name==='check'?['GO='+skipWrapper]:name==='assets'?['GO='+wrapper]:[]),...(name==='bench-browser'?['BENCH_REPORT='+join(metaDir,'browser-report.json')]:[])];
  const log = join(logDir,name+'-'+randomUUID()+'.txt'), started = new Date().toISOString();
  const gateEnvironment = {GOFLAGS:environment.GOFLAGS,CGO_ENABLED:environment.CGO_ENABLED,PLAYWRIGHT_BROWSERS_PATH:environment.PLAYWRIGHT_BROWSERS_PATH,go};
  const base = {phase:'preflight',exclusions:name==='check'?[excludedTest]:[],revision,revision_before:revision,status_before:'',command:args,log,started,environment:gateEnvironment,inputs_before:before.identity};
  const header = 'revision='+revision+'\nstatus-before:\nstarted='+started+'\ncommand='+JSON.stringify(args)+'\n';
  const newLog = openSync(log,'wx');
  try { appendFileSync(newLog,header); } finally { closeSync(newLog); }
  await Bun.write(metaPath,JSON.stringify({...base,running:true},null,2)+'\n');
  console.log('Starting gate:',name,started);
  const fd = openSync(log,'a');
  let exitCode: number;
  try { exitCode = await Bun.spawn(args,{cwd:source,env:environment,stdout:fd,stderr:fd}).exited; }
  finally { closeSync(fd); }
  const status = run(['git','status','--porcelain']);
  const revisionAfter = run(['git','rev-parse','HEAD']);
  // A snapshot failure leaves the running record intact and blocks automatic reuse.
  const after = await snapshotInputs(source,overlay,executionAssets);
  const passed = exitCode === 0 && status === '' && revisionAfter === revision && sameInputs(before.identity,after.identity);
  appendFileSync(log,'\nexit_code='+exitCode+'\nstatus-after:\n'+status+(status?'\n':''));
  const logSHA256 = createHash('sha256').update(await Bun.file(log).bytes()).digest('hex');
  await Bun.write(metaPath,JSON.stringify({...base,log_sha256:logSHA256,running:false,finished:new Date().toISOString(),exit_code:exitCode,revision_after:revisionAfter,outcome:passed?'passed':'failed',status_after:status,inputs_after:after.identity},null,2)+'\n');
  console.log('Finished gate:',name,'exit',exitCode);
  if (!passed) throw Error('gate failed or changed inputs; preserve observations and investigate: '+name);
  assertClean();
}
assertClean();
await Bun.write(join(metaDir,'complete.json'),JSON.stringify({phase:'preflight',excluded_test:excludedTest,revision,suites:releaseSuites,finished:new Date().toISOString()},null,2)+'\n');
console.log('Preflight completed with the explicit stale-receipt exclusion. This is not final acceptance. Refresh receipts, freeze the next revision, then run all final gates without exclusions.');
