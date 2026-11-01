// Preflight receipts only. This script cannot produce a release report or approval.
import { join, dirname } from 'node:path';
import { createHash } from 'node:crypto';
import { mkdir, writeFile, mkdtemp, rename, rm } from 'node:fs/promises';
import { existsSync } from 'node:fs';

const [revision, source, work, assets] = Bun.argv.slice(2);
if (!/^[a-f0-9]{40}$/.test(revision ?? '') || ![source, work, assets].every(p => p?.startsWith('/') && !/\s/.test(p))) throw Error('supply full revision and absolute source/work/assets');
const { snapshotInputs, validateCapturedInputs, releaseSuites, sameInputs } = await import(join(source, 'tools/release-inputs.ts'));
const { assertionWitnesses } = await import(join(source, 'tools/assertion-witness.ts'));
const git = (...args: string[]) => {
  const p = Bun.spawnSync(['git', '-C', source, ...args]);
  if (p.exitCode) throw Error(p.stderr.toString());
  return p.stdout.toString().trim();
};
const clean = () => { if (git('rev-parse', 'HEAD') !== revision || git('status', '--porcelain')) throw Error('preflight source changed'); };
clean();
if (Bun.spawnSync(['sh', join(source, 'tools/workpaths.sh'), source]).stdout.toString().trim() !== work) throw Error('work differs from source resolver');
const metaDir = join(work, 'runs/preflight-' + revision.slice(0, 12));
const complete = await Bun.file(join(metaDir, 'complete.json')).json();
if (complete.phase !== 'preflight' || complete.excluded_test !== '^TestRepositoryEvidence$' || complete.revision !== revision || !sameInputs(complete.suites, releaseSuites)) throw Error('preflight incomplete or exclusion differs');
const sha = (b: Uint8Array | string) => createHash('sha256').update(b).digest('hex');
const plain = (s: string) => s.replace(/\x1b\[[0-9;]*m/g, '');
const raw: Record<string, Uint8Array> = {}, logs: Record<string, string> = {}, meta: Record<string, any> = {};
for (const name of releaseSuites) {
  const m = await Bun.file(join(metaDir, name + '.json')).json();
  const b = await Bun.file(m.log).bytes(), text = new TextDecoder().decode(b);
  if (m.phase !== 'preflight' || !sameInputs(m.exclusions, name === 'check' ? ['^TestRepositoryEvidence$'] : []) || m.revision !== revision || m.running || m.exit_code !== 0 || m.status_before !== '' || m.status_after !== '' || m.log_sha256 !== sha(b) || !text.startsWith('revision=' + revision + '\nstatus-before:\n') || !text.endsWith('exit_code=0\nstatus-after:\n')) throw Error('invalid preflight observation ' + name);
  const expectedGo = name === 'check' ? join(metaDir, 'go-json-excluding-stale-receipt') : name === 'assets' ? join(metaDir, 'go-json') : undefined;
  const expectedCommand = ['make', name, ...(expectedGo ? ['GO=' + expectedGo] : []), ...(name === 'bench-browser' ? ['BENCH_REPORT=' + join(metaDir, 'browser-report.json')] : [])];
  const header = text.split('\n');
  if (!sameInputs(m.command, expectedCommand) || header[2] !== 'started=' + m.started || header[3] !== 'command=' + JSON.stringify(expectedCommand) || header.filter(line => line.startsWith('command=')).length !== 1) throw Error('preflight command/observation differs ' + name);
  raw[name] = b; logs[name] = plain(text); meta[name] = m;
}
const count = (text: string, noun: string, expected: number) => {
  const matches = [...text.matchAll(new RegExp('^(\\d+) ' + noun + ' \\((\\d+) passed\\)$', 'gm'))];
  if (matches.length !== 1 || Number(matches[0][1]) !== expected || matches[0][1] !== matches[0][2]) throw Error('incomplete ' + noun);
};
count(logs.bdd, 'scenarios', 60); count(logs.bdd, 'steps', 332);
count(logs.browser, 'scenarios', 7); count(logs.browser, 'steps', 44);
const events = logs.check.split('\n').filter(s => s.startsWith('{')).map(s => JSON.parse(s));
if (events.some(e => e.Test === 'TestRepositoryEvidence')) throw Error('stale receipt test unexpectedly selected in preflight');
if (events.some(e => e.Action === 'fail' || (e.Action === 'skip' && e.Test))) throw Error('failed or skipped native package/test in preflight');
for (const event of events.filter(e => e.Action === 'skip' && !e.Test)) {
  if (!events.some(e => e.Package === event.Package && e.Action === 'output' && /\[no test files\]/.test(e.Output ?? ''))) throw Error('unexplained skipped native package');
}
const manifest = await Bun.file(join(source, 'tests/assertion-execution.json')).json();
const catalogue = await Bun.file(join(source, 'specs/tsuri-release-assertions.json')).json();
if (!Array.isArray(catalogue.scenarios) || catalogue.scenarios.length !== 29 || new Set(catalogue.scenarios.map((s: any) => s.id)).size !== 29) throw Error('duplicate or incomplete catalogue scenarios');
const scenarioIDs = new Map<string, string[]>(catalogue.scenarios.map((s: any) => [s.id, s.assertions]));
const ids = [...scenarioIDs.values()].flat();
if (scenarioIDs.size !== 29 || ids.length !== 210 || new Set(ids).size !== 210) throw Error('catalogue inventory differs');
const witnessed = await assertionWitnesses(source, ids, manifest, { bdd: logs.bdd, check: logs.check, suites: logs });
const benchmark = await Bun.file(join(metaDir, 'browser-report.json')).json();
if (benchmark.verdict !== 'pass') throw Error('benchmark rejected preflight');
const frozen = await snapshotInputs(source, join(metaDir, 'inputs/overlay.json'), join(metaDir, 'inputs/assets'));
const candidate = await snapshotInputs(source, join(work, 'runs/release/overlay.json'), assets);
if (!sameInputs(candidate.identity.files, frozen.identity.files)) throw Error('producer assets differ from executed copies');
validateCapturedInputs(frozen, meta, benchmark, logs.assets);
const versions = await Bun.file(join(metaDir, 'runtime-versions.json')).json();
if (!versions.go.includes('go1.27.1') || !versions.playwright_version) throw Error('missing runtime identities');
for (const name of ['TestMultiEngineSearch', 'TestMultiEngineFieldSearch']) if (!logs.differential.includes('--- PASS: ' + name)) throw Error('missing differential ' + name);
for (const engine of ['chromium', 'firefox', 'webkit']) if (!logs.differential.includes(engine)) throw Error('missing engine ' + engine);
for (const target of ['linux/amd64','linux/arm64','darwin/amd64','darwin/arm64','windows/amd64']) if (!logs['cross-build'].includes('Cross-compiling CLI ' + target + ' (not platform execution)')) throw Error('missing cross-build ' + target);
if (!logs.bdd.includes('--- PASS: TestFieldDemoBrowser')) throw Error('missing actual preview driver');
const tracked = git('ls-tree', '-r', '--name-only', revision).split('\n');
const contracts = new Map<string, {steps: number, browser: boolean}>();
let total = 0;
for (const file of tracked.filter(f => /^specs\/features\/.*\.feature$/.test(f))) {
  let tags: string[] = [], inherited: string[] = [], active: any;
  const finish = () => {
    if (!active) return;
    const n = active.steps * (active.outline ? active.rows : 1);
    if (!active.external) {
      total += n;
      if (!active.seedExempt) {
        const prior = contracts.get(active.id);
        contracts.set(active.id, {steps:n + (prior?.steps ?? 0), browser:active.browser || prior?.browser || false});
      }
    }
    active = undefined;
  };
  for (const line of (await Bun.file(join(source, file)).text()).split('\n')) {
    const l = line.trim();
    if (l.startsWith('@')) { tags.push(...l.split(/\s+/)); continue; }
    if (l.startsWith('Feature:')) { inherited = tags; tags = []; continue; }
    if (/^Scenario(?: Outline)?:/.test(l)) {
      finish(); const t = [...inherited, ...tags]; tags = [];
      const id = t.find(x => /^@SC-\d+$/.test(x)); if (!id) throw Error('untagged scenario');
      active = {id:id.slice(1),steps:0,outline:l.startsWith('Scenario Outline'),rows:0,examples:false,header:false,external:t.includes('@consumer-external'),seedExempt:t.includes('@seed-exempt'),browser:t.includes('@browser')}; continue;
    }
    if (!active) continue;
    if (/^(Given|When|Then|And|But)\s/.test(l)) active.steps++;
    if (l.startsWith('Examples:')) { active.examples = true; active.header = false; }
    if (active.examples && l.startsWith('|')) { if (active.header) active.rows++; else active.header = true; }
  }
  finish();
}
if (total !== 332 || contracts.size !== 29) throw Error('source scenario counters differ');
const inventory = (await Bun.file(join(source, 'specs/tsuri-traceability-seed.json')).json()).scenarios.filter((s: any) => s.profile !== 'consumer-external');
const seeded = inventory.map((s: any) => s.id);
if (inventory.length !== 29 || new Set(seeded).size !== 29 || !sameInputs([...seeded].sort(), [...scenarioIDs.keys()].sort()) || !sameInputs([...seeded].sort(), [...contracts.keys()].sort())) throw Error('seed/catalogue/contracts differ');
const nativeNames = new Set(manifest.assertions.flatMap((a: any) => a.native.flatMap((d: any) => d.tests.map((t: string) => d.package + ':' + t))));
if (nativeNames.size !== 149) throw Error('reviewed native inventory differs');
// Build every output in memory before writing. The source is never modified.
const prefix = 'tests/preflight-support/' + revision;
const output = join(metaDir, 'refresh');
if (existsSync(output)) throw Error('refuse to overwrite existing refresh output');
const files: Record<string, Uint8Array | string> = {};
const support = (name: string, data: Uint8Array | string) => { files[prefix + '/' + name] = data; };
for (const name of releaseSuites) { support('logs/' + name + '.txt', raw[name]); support('metadata/' + name + '.json', JSON.stringify(meta[name], null, 2) + '\n'); }
support('assertion-witness.json', JSON.stringify({schema:'tsuri-assertion-witness-v1',phase:'preflight',revision,excluded_test:'^TestRepositoryEvidence$',assertions:witnessed}, null, 2) + '\n');
support('runtime-versions.json', JSON.stringify(versions, null, 2) + '\n');
support('browser-report.json', JSON.stringify(benchmark, null, 2) + '\n');
support('release-inputs.json', JSON.stringify(frozen.identity, null, 2) + '\n');
support('release-overlay.json', frozen.overlay);
for (const [name, bytes] of Object.entries(frozen.files)) support('release-assets/' + name, bytes as Uint8Array);
// Exact source bytes remain reproducible even when later tooling changes.
const sourceArchive = Bun.spawnSync(['git','-C',source,'archive',revision]);
if (sourceArchive.exitCode) throw Error('cannot archive observed source');
support('source.tar', sourceArchive.stdout);
support('go-json', await Bun.file(join(metaDir,'go-json')).bytes());
support('go-json-excluding-stale-receipt', await Bun.file(join(metaDir,'go-json-excluding-stale-receipt')).bytes());
support('run-preflight.ts', await Bun.file(join(import.meta.dir,'run-preflight.ts')).bytes());
support('refresh-preflight.ts', await Bun.file(import.meta.path).bytes());
support('README.md', `# Preflight observations at ${revision}\n\nThese observations append scenario receipts only. The check command explicitly excludes TestRepositoryEvidence because earlier receipts were stale. No final release report or approval is produced. Every other required assertion witness and suite was observed; 149 named native requirements, 60 standalone scenarios/332 steps and 7 browser scenarios/44 steps. Historical receipts remain unchanged. Exact commands, assets, source revision, log digests and runtime identities are linked below. Final gates must run again at the evidence commit with no exclusion.\n\nsource.tar is the exact git archive of the observed source. Tooling inputs are retained there, rather than linked as current-tree fixtures, because later reviewed tooling changes must not relabel these historical observations. Product/test/spec input hashes still bind current paths, while all source and tool bytes bind the archived source hash.\n`);
const fixtures: Record<string,string> = {};
for (const f of tracked.filter(f => !f.startsWith('tests/evidence/') && !f.startsWith('tests/preflight-support/') && !f.startsWith('client/dist/') && !f.startsWith('tools/') && (f.startsWith('testdata/') || f.startsWith('specs/') || /\.(go|js|ts|sh|json)$/.test(f) || ['Makefile','go.mod','go.sum'].includes(f)))) fixtures[f] = sha(await Bun.file(join(source,f)).bytes());
for (const [path, bytes] of Object.entries(files)) fixtures[path] = sha(bytes);
const quote = (s: string) => "'" + s.replaceAll("'", "'\\''") + "'";
const command = (name: string) => 'CGO_ENABLED=0 GOFLAGS=' + quote(meta[name].environment.GOFLAGS) + ' PLAYWRIGHT_BROWSERS_PATH=' + quote(meta[name].environment.PLAYWRIGHT_BROWSERS_PATH) + ' ' + meta[name].command.map(quote).join(' ');
const mapping = new Map<string,any>(manifest.assertions.map((a: any) => [a.id,a]));
for (const spec of inventory) {
  const c = contracts.get(spec.id), assertionIDs = scenarioIDs.get(spec.id)!;
  if (!c?.steps) throw Error('unexecuted scenario ' + spec.id);
  const native = new Set<string>(), suites = new Set<string>(['bdd']);
  for (const id of assertionIDs) {
    const row = mapping.get(id);
    for (const d of row.native) for (const t of d.tests) native.add(d.package + ':' + t);
    for (const suite of row.suites) suites.add(suite);
  }
  if (native.size) suites.add('check');
  const path = 'tests/evidence/' + spec.id + '.json', record = await Bun.file(join(source,path)).json();
  if (record.scenario !== spec.id || record.runs.some((r: any) => r.revision === revision && r.result === 'passed')) throw Error('receipt identity or duplicate revision ' + spec.id);
  const runtimes: any[] = [{name:'native',version:'go1.27.1'}];
  if (c.browser || ['SC-001','SC-016','SC-022'].includes(spec.id)) runtimes.push({name:'browser',version:spec.id === 'SC-001' ? versions.playwright_version : benchmark.browser,client_build_id:frozen.provenance.build_id,client_sources:frozen.provenance.sources});
  record.requirements = spec.requirements; record.feature = spec.feature;
  record.runs.push({result:'passed',revision,clean:true,command:[...suites].map(command).join('\n'),exit_code:0,environment:{os_arch:'linux/amd64',go:'go1.27.1',runner:'Godog v0.16.0; complete native JSON observations; preflight'},fixtures,assertions:Object.fromEntries(assertionIDs.map(id => [id,'passed'])),steps:{passed:c.steps+native.size,failed:0,skipped:0,undefined:0,pending:0},runtimes,note:`Observed at this exact clean revision. Preflight check explicitly excluded only TestRepositoryEvidence (stale receipts); no final release gate or approval is claimed. All ${native.size} mapped native units for this scenario passed alongside ${c.steps} Godog steps. Full reviewed map has 210 observed assertion witnesses and 149 named native requirements. Supporting exact-input metadata/raw log hashes and source/body witnesses are preserved under ${prefix}. Historical runs unchanged. Final acceptance requires a later frozen evidence revision and all eight gates without exclusion.`});
  files[path] = JSON.stringify(record,null,2)+'\n';
}
clean();
const after = await snapshotInputs(source, frozen.identity.overlay_path, frozen.identity.asset_dir);
if (!sameInputs(after.identity, frozen.identity)) throw Error('execution inputs changed during refresh');
const staging = await mkdtemp(join(metaDir, 'refresh-prepare-'));
try {
  for (const [path, bytes] of Object.entries(files)) {
    const target = join(staging,path); await mkdir(dirname(target),{recursive:true}); await writeFile(target,bytes,{flag:'wx'});
  }
  clean();
  if (existsSync(output)) throw Error('another refresh published output');
  await rename(staging, output);
} catch (error) {
  await rm(staging,{recursive:true,force:true});
  throw error;
}
console.log(JSON.stringify({phase:'preflight',revision,output,scenarioReceipts:29,assertionWitnesses:210,nativeNames:nativeNames.size,fixtures:Object.keys(fixtures).length,files:Object.keys(files).length,releaseReport:false},null,2));
