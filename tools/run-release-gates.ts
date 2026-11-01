import {join} from 'node:path';
import {mkdir, chmod} from 'node:fs/promises';
import {openSync, closeSync, appendFileSync, existsSync} from 'node:fs';
import {releaseSuites, snapshotInputs, validateGateInputs, sameInputs} from './release-inputs';

const [revision, source, work, assets] = Bun.argv.slice(2);
if (!/^[a-f0-9]{40}$/.test(revision ?? '') || ![source,work,assets].every(p => p?.startsWith('/') && !/\s/.test(p))) throw Error('supply revision and absolute whitespace-free source, work and asset paths');
const run = (args: string[]) => {
  const p = Bun.spawnSync(args, {cwd:source});
  if (p.exitCode) throw Error(p.stderr.toString());
  return p.stdout.toString().trim();
};
if (run(['sh','tools/workpaths.sh',source]) !== work) throw Error('work must be the source resolver root');
if (process.env.TSURI_HARNESS !== 'release-gates') {
  const child = Bun.spawn(['bash','tools/run-harness.sh','release-gates','tests','bun',join(source,'tools/run-release-gates.ts'),revision,source,work,assets], {
    cwd:source, env:{...process.env, TSURI_TMP_ROOT:work, TSURI_HARNESS_EXCLUSIVE:'1'}, stdout:'inherit', stderr:'inherit'
  });
  process.exit(await child.exited);
}
const assertClean = () => {
  if (run(['git','rev-parse','HEAD']) !== revision || run(['git','status','--porcelain'])) throw Error('release source identity changed');
};
assertClean();
run(['make','temp-dirs']);
const overlay = join(work,'runs/release/overlay.json');
const initial = await snapshotInputs(source,overlay,assets);
const metaDir = join(work,'runs/final-'+revision.slice(0,12)), logDir = join(work,'logs/final-'+revision.slice(0,12));
await mkdir(metaDir,{recursive:true}); await mkdir(logDir,{recursive:true});
const go = Bun.which('go'); if (!go) throw Error('Go toolchain missing');
const wrapper = join(work,'runs/assertion-drivers/go-json');
await mkdir(join(work,'runs/assertion-drivers'),{recursive:true});
const wrapperText = '#!/bin/sh\nif [ "$1" = test ]; then\n shift\n exec ' + "'"+go.replaceAll("'", "'\\''")+"'" + ' test -json -count=1 "$@"\nfi\nexec ' + "'"+go.replaceAll("'", "'\\''")+"'" + ' "$@"\n';
if (await Bun.file(wrapper).exists() && await Bun.file(wrapper).text() !== wrapperText) throw Error('existing Go JSON wrapper differs; investigate before replacing it');
await Bun.write(wrapper,wrapperText); await chmod(wrapper,0o755);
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
  const before = await snapshotInputs(source,overlay,assets);
  if (!sameInputs(before.identity,initial.identity)) throw Error('release inputs changed between gates');
  const metaPath = join(metaDir,name+'.json');
  if (await Bun.file(metaPath).exists()) {
    const prior = await Bun.file(metaPath).json();
    validateGateInputs(before,prior);
    const log = await Bun.file(prior.log).text();
    if (prior.revision !== revision || prior.running || prior.exit_code !== 0 || prior.status_before !== '' || prior.status_after !== '' || !log.startsWith('revision='+revision+'\nstatus-before:\n') || !log.endsWith('exit_code=0\nstatus-after:\n')) throw Error('prior gate failed or incomplete; investigate without overwriting: '+name);
    console.log('Preserving completed exact-input gate:',name); continue;
  }
  const args = ['make',name,...(['check','assets'].includes(name)?['GO='+wrapper]:[]),...(name==='bench-browser'?['BENCH_REPORT='+join(metaDir,'browser-report.json')]:[])];
  const log = join(logDir,name+'.txt'), started = new Date().toISOString();
  const gateEnvironment = {GOFLAGS:environment.GOFLAGS,CGO_ENABLED:environment.CGO_ENABLED,PLAYWRIGHT_BROWSERS_PATH:environment.PLAYWRIGHT_BROWSERS_PATH,go};
  const base = {revision,status_before:'',command:args,log,started,environment:gateEnvironment,inputs_before:before.identity};
  await Bun.write(log,'revision='+revision+'\nstatus-before:\nstarted='+started+'\ncommand='+JSON.stringify(args)+'\n');
  await Bun.write(metaPath,JSON.stringify({...base,running:true},null,2)+'\n');
  console.log('Starting gate:',name,started);
  const fd = openSync(log,'a');
  let exitCode: number;
  try { exitCode = await Bun.spawn(args,{cwd:source,env:environment,stdout:fd,stderr:fd}).exited; }
  finally { closeSync(fd); }
  const status = run(['git','status','--porcelain']);
  // A snapshot failure leaves the running record intact and blocks automatic reuse.
  const after = await snapshotInputs(source,overlay,assets);
  appendFileSync(log,'\nexit_code='+exitCode+'\nstatus-after:\n'+status+(status?'\n':''));
  await Bun.write(metaPath,JSON.stringify({...base,running:false,finished:new Date().toISOString(),exit_code:exitCode,status_after:status,inputs_after:after.identity},null,2)+'\n');
  console.log('Finished gate:',name,'exit',exitCode);
  if (exitCode || status || !sameInputs(before.identity,after.identity)) throw Error('gate failed or changed inputs; preserve observations and investigate: '+name);
  assertClean();
}
assertClean();
await Bun.write(join(metaDir,'complete.json'),JSON.stringify({revision,suites:releaseSuites,finished:new Date().toISOString()},null,2)+'\n');
console.log('All execution gates completed. Capture and independent approval are separate.');
