//go:build bdd

package bdd

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/cucumber/godog"
)

// TestWorkerLifecycle uses the existing Chromium driver and Playwright browser
// discovery. It imports the source entry and runs the source dispatcher, without
// a published index, dist assets or a TinyGo build. These are component checks
// beside SC-006, not evidence for real-WASM or network acceptance.
func TestWorkerLifecycle(t *testing.T) {
	entry, err := os.ReadFile("../../client/src/tsuri.js")
	if err != nil {
		t.Fatal(err)
	}
	worker, err := os.ReadFile("../../client/src/worker.js")
	if err != nil {
		t.Fatal(err)
	}
	assets := map[string][]byte{
		"core.wasm":    {0, 97, 115, 109, 1, 0, 0, 0},
		"wasm_exec.js": []byte(reactorStub),
		"worker.js":    worker,
	}
	refs := map[string]any{}
	for name, body := range assets {
		refs[name] = map[string]any{"size": len(body), "digest": fmt.Sprintf("%x", sha256.Sum256(body))}
	}
	if strings.Count(string(entry), "/*@ASSETS*/{}") != 1 {
		t.Fatal("source entry asset marker changed; review the fixture injection")
	}
	module := strings.Replace(string(entry), "/*@ASSETS*/{}", jsLiteral(refs), 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<!doctype html><title>worker lifecycle</title>")
		case "/entry.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, module)
		default:
			body, ok := assets[strings.TrimPrefix(r.URL.Path, "/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(body)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	// TestFeatures closes the shared browser but leaves its sync.Once set.
	// Non-parallel only: these unsynchronised globals are shared with TestFeatures.
	// Reset only harness state so both tests can run sequentially in one suite.
	stopBrowser()
	sharedBrowser, sharedBrowserErr = nil, nil
	browserOnce = sync.Once{}
	defer func() {
		stopBrowser()
		sharedBrowser, sharedBrowserErr = nil, nil
		browserOnce = sync.Once{}
	}()

	cases := []struct {
		name string
		js   string
	}{
		{"compile_failure", lifecycleEntryMock + lifecycleCompileFailure},
		{"constructor_failure", lifecycleEntryMock + lifecycleConstructorFailure},
		{"close_pending", lifecycleEntryMock + lifecycleClosePending},
		{"unknown_response", lifecycleEntryMock + lifecycleUnknownResponse},
		{"init_failure", lifecycleEntryMock + lifecycleInitFailure},
		{"worker_error", lifecycleEntryMock + lifecycleWorkerError},
		{"messageerror", lifecycleEntryMock + lifecycleMessageError},
		{"malformed_protocol", lifecycleEntryMock + lifecycleMalformedProtocol},
		{"send_failure_recovery", lifecycleEntryMock + lifecycleSendFailure},
		{"operation_failure_recovery", lifecycleEntryMock + lifecycleOperationFailure},
		{"terminal_notification", lifecycleEntryMock + lifecycleTerminalNotification},
		{"entry_reactor_normal_return_and_trap", lifecycleEntryReactor},
	}
	for _, scenario := range []string{"queue", "paths", "trap", "stale", "missing", "version", "import", "start", "init_trap", "misuse", "done"} {
		cases = append(cases, struct {
			name string
			js   string
		}{
			"reactor_" + scenario, "return await reactorCheck(" + jsLiteral(scenario) + ", " + jsLiteral(reactorStub+string(worker)) + ");"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := openPage(srv.URL + "/")
			if err != nil {
				t.Fatal(err) // Missing Chromium is a failure, never a skip.
			}
			defer p.close()
			body := tc.js
			if strings.HasPrefix(body, lifecycleEntryMock) {
				body += lifecycleEntryMockCleanup
			}
			script := "(async () => {\n" + lifecycleAssertions + reactorBrowserHarness + "\nconst expectedWorkerSource = " + jsLiteral(reactorStub+"\n;\n"+string(worker)) + ";\nreturn await guard((async () => {\n" + body + "\nreturn true;\n})(), 'whole lifecycle case', 20000);\n})()"
			if tc.name == "reactor_paths" {
				var result struct {
					OK, Limited       bool
					Allowed, Rejected int
					Requests          []struct{ Path, Cache string }
				}
				suite := godog.TestSuite{Name: "layout-worker", ScenarioInitializer: func(sc *godog.ScenarioContext) {
					sc.Step(`^a worker using the source dispatcher and a scalar reactor fixture$`, func() error {
						if !strings.Contains(script, jsLiteral(reactorStub+string(worker))) || !strings.Contains(script, "reactor_version") {
							return fmt.Errorf("source fixture not loaded")
						}
						return nil
					})
					sc.Step(`^the transport requests head, manifest and object paths$`, func() error { return p.eval(script, &result) })
					sc.Step(`^canonical requests use the required cache policy and byte limit$`, func() error {
						if !result.OK || !result.Limited || result.Allowed != 3 || len(result.Requests) != 4 || result.Requests[0].Cache != "no-cache" || result.Requests[1].Cache != "default" || result.Requests[2].Cache != "default" {
							return fmt.Errorf("canonical admission: %+v", result)
						}
						return nil
					})
					sc.Step(`^manifest JSON, fragment namespaces and non-canonical suffixes fail before fetch$`, func() error {
						if result.Rejected != 9 || len(result.Requests) != 4 {
							return fmt.Errorf("rejected admission: %+v", result)
						}
						return nil
					})
				}, Options: &godog.Options{Format: "progress", Paths: []string{"../../internal/browsercore/specs/worker.feature"}, Strict: true, TestingT: t}}
				if suite.Run() != 0 {
					t.Fatal("worker admission scenarios failed")
				}
			} else if err := p.eval(script, nil); err != nil {
				t.Fatalf("SC-006 lifecycle/%s: %v", tc.name, err)
			}
		})
	}
}

// Fixture deadlines bound missing events independently of lifecycle errors.
const lifecycleAssertions = `
const assert = (ok, message) => { if (!ok) throw new Error(message); };
const guard = async (promise, label, timeout = 5000) => {
  let timer;
  try { return await Promise.race([promise, new Promise((_, reject) => {
    timer = setTimeout(() => reject(Object.assign(new Error('fixture timeout: ' + label),
      {code: 'fixture_timeout'})), timeout);
  })]); } finally { clearTimeout(timer); }
};
const rejection = promise => Promise.resolve(promise).then(
  () => { throw new Error('expected rejection'); },
  error => { assert(error && typeof error.message === 'string' && error.message.length > 0, 'missing error message'); return error; });
const errorShape = error => assert(error && typeof error.code === 'string' && error.code.length > 0
  && typeof error.message === 'string' && error.message.length > 0, 'invalid error shape');
const code = (error, expected) => { errorShape(error); assert(error.code === expected,
  'expected ' + expected + ', got ' + error.code + ': ' + error.message); };
const has = (value, key) => Object.prototype.hasOwnProperty.call(value, key);
const responseShape = (data, id, ok) => {
  assert(data && data.id === id && data.ok === ok && !has(data, 'type'), 'wrong response id/ok/type');
  if (ok) assert(has(data, 'value') && !has(data, 'error'), 'invalid success fields');
  else { assert(!has(data, 'value'), 'failure contains value'); errorShape(data.error); }
};
const terminalShape = data => {
  assert(data && data.type === 'terminal' && !has(data, 'id') && !has(data, 'ok') && !has(data, 'value'),
    'invalid terminal envelope'); code(data.error, 'worker_failed');
};
const fatalObserver = () => {
  let first, reject;
  const promise = new Promise((_, r) => { reject = r; });
  promise.catch(() => {});
  return { fail(error) { if (!first) { first = error; reject(error); } },
    check() { if (first) throw first; },
    async checked(p, label) { this.check(); const value = await guard(Promise.race([p, promise]), label);
      this.check(); return value; } };
};
`

// Track pending callbacks through Map's public methods; no production test hook
// or transformed call implementation is needed. Other maps are ignored unless
// their values contain the entry's resolve/reject pair.
const lifecycleEntryMock = `
const NativeMap = globalThis.Map, NativeWorker = globalThis.Worker;
const nativeCompile = WebAssembly.compile, nativeCreate = URL.createObjectURL, nativeRevoke = URL.revokeObjectURL;
const urls = new NativeMap(), workers = [];
const compileError = Object.assign(new Error('fixture compile failed'), {code: 'fixture_compile'});
const constructorError = Object.assign(new Error('fixture constructor failed'), {code: 'fixture_constructor'});
const compiledModule = Object.freeze({fixtureModule: true});
const blobChecks = [];
let compileCalls = 0, constructorFailure = false;
try {
URL.createObjectURL = blob => { assert(blob instanceof Blob && blob.type === 'text/javascript', 'wrong worker Blob');
  const url = nativeCreate.call(URL, blob); urls.set(url, {blob, revoked: 0}); return url; };
URL.revokeObjectURL = url => { assert(urls.has(url), 'revoking unknown Blob URL'); urls.get(url).revoked++;
  return nativeRevoke.call(URL, url); };
const maps = [];
globalThis.Map = class extends NativeMap {
  constructor(...args) { super(...args); maps.push(this); }
};
const retained = () => maps.reduce((n, m) => n + [...m.values()].filter(
  v => v && typeof v.resolve === 'function' && typeof v.reject === 'function').length, 0);

let compileFailure = false, initFailure = false;
WebAssembly.compile = async bytes => {
  compileCalls++;
  assert(JSON.stringify([...bytes]) === JSON.stringify([0,97,115,109,1,0,0,0]), 'compile bytes differ');
  if (compileFailure) throw compileError;
  return compiledModule;
};
globalThis.Worker = class {
  constructor(url) {
    assert(compileCalls > 0 && !compileFailure, 'Worker constructed before successful compile');
    assert(urls.has(url) && urls.get(url).revoked === 0, 'Worker source is not live fixture Blob');
    blobChecks.push(urls.get(url).blob.text().then(source => {
      assert(source === expectedWorkerSource, 'wrong Blob source');
    }));
    if (constructorFailure) throw constructorError;
    this.url = url; this.posts = []; this.terminations = 0; workers.push(this);
  }
  terminate() { this.terminations++; }
  reply(data) { assert(typeof this.onmessage === 'function', 'message handler absent'); this.onmessage({data}); }
  postMessage(request) {
    this.posts.push(request);
    if (this.throwNext) { this.throwNext = false; throw Object.assign(new Error('clone failed'), {name: 'DataCloneError'}); }
    assert(Number.isSafeInteger(request.id) && request.id > 0 && Array.isArray(request.args), 'invalid request');
    if (request.op === 'init') {
      assert(request.id === 1 && this.posts.length === 1 && request.args.length === 3
        && request.args[0] === compiledModule && request.args[1] === location.origin + '/'
        && request.args[2] === '{}', 'wrong init payload');
    }
    if (request.op === 'init') queueMicrotask(() => this.reply(initFailure
      ? {id: request.id, ok: false, error: {code: 'init_failed', message: 'fixture open failed'}}
      : {id: request.id, ok: true, value: ['en']}));
  }
};
const {start} = await guard(import('/entry.js'), 'entry import');
const load = () => start({headURL: location.origin + '/head.json', head: {format_major: 3},
  headText: '{}', assetBase: location.origin + '/'});
const ready = async () => {
  const before = compileCalls, count = workers.length;
  const client = await guard(load(), 'entry init');
  assert(compileCalls === before + 1 && workers.length === count + 1, 'compile/Worker path bypassed');
  const w = workers[count];
  assert(w.posts.length === 1 && urls.get(w.url).revoked === 1, 'init/Blob cleanup bypassed');
  await Promise.all(blobChecks);
  return client;
};
const rejectTerminal = async (client, w, trigger) => {
  const first = rejection(client.stats()), second = rejection(client.analyseQuery('fish', 'en'));
  assert(retained() === 2, 'two requests must be pending before failure');
  trigger();
  const errors = await guard(Promise.all([first, second]), 'pending terminal calls');
  errors.forEach(e => { code(e, 'worker_failed'); assert(e.message === errors[0].message, 'terminal cause changed'); });
  assert(retained() === 0, 'terminal pending callbacks retained');
  assert(w.terminations === 1, 'terminal failure must terminate once');
  const before = w.posts.length;
  const future = await guard(rejection(client.stats()), 'future terminal call');
  code(future, 'worker_failed'); assert(future.message === errors[0].message, 'future terminal cause changed');
  assert(w.posts.length === before, 'future call posted to terminal worker');
  trigger(); client.close(); client.close();
  assert(w.terminations === 1 && retained() === 0, 'repeated terminal/close is not idempotent');
};
`

const lifecycleCompileFailure = `
compileFailure = true;
const error = await guard(rejection(load()), 'compile rejection');
assert(error === compileError && error.code === 'fixture_compile' && error.message === 'fixture compile failed',
  'unrelated rejection substituted for compile error');
assert(compileCalls === 1 && workers.length === 0, 'compile failure path bypassed/constructed Worker');
`

const lifecycleInitFailure = `
initFailure = true;
const error = await guard(rejection(load()), 'init rejection');
code(error, 'init_failed'); assert(error.message === 'fixture open failed', 'wrong init error');
assert(compileCalls === 1 && workers[0].posts.length === 1, 'init failure path bypassed');
await Promise.all(blobChecks);
assert(urls.get(workers[0].url).revoked === 1, 'init failure leaked Blob URL');
assert(workers.length === 1 && workers[0].terminations === 1, 'init failure did not terminate exactly once');
assert(retained() === 0, 'init failure retained callbacks');
`

const lifecycleWorkerError = `
const client = await ready(), w = workers[0];
await rejectTerminal(client, w, () => {
  assert(typeof w.onerror === 'function', 'error handler absent');
  w.onerror({message: 'fixture worker error', preventDefault() {}});
});
`

const lifecycleMessageError = `
const client = await ready(), w = workers[0];
await rejectTerminal(client, w, () => {
  assert(typeof w.onmessageerror === 'function', 'messageerror handler absent');
  w.onmessageerror({message: 'fixture deserialisation failure', preventDefault() {}});
});
`

const lifecycleMalformedProtocol = `
// Each invalid envelope targets a live request; none may silently lose it.
for (const malformed of [id => ({id, ok: false}), id => ({id, ok: 'yes', value: {}}),
  id => ({id, ok: false, error: 'bad'}), () => null,
  () => ({ok: true, value: {}}), ...[null, 0, -1, 1.5, '2', {}, Number.MAX_SAFE_INTEGER + 1].map(
    invalid => () => ({id: invalid, ok: true, value: {}})),
  id => ({id, ok: true}), id => ({id, ok: true, value: {}, error: {code: 'bad', message: 'bad'}}),
  id => ({id, ok: false, value: {}, error: {code: 'bad', message: 'bad'}}),
  id => ({id, ok: false, error: {code: '', message: 'bad'}}),
  id => ({id, ok: false, error: {code: 'bad', message: ''}}),
  id => ({id, ok: false, error: {code: 1, message: 'bad'}}),
  id => ({id, ok: false, error: {code: 'bad', message: 1}})]) {
  const client = await ready(), w = workers[workers.length - 1];
  await rejectTerminal(client, w, () => w.reply(malformed(w.posts[w.posts.length - 1].id)));
}
`

const lifecycleSendFailure = `
const client = await ready(), w = workers[0];
for (let i = 0; i < 2; i++) {
  w.throwNext = true;
  const error = await guard(rejection(client.stats()), 'synchronous send failure');
  assert(error.name === 'DataCloneError' && error.message === 'clone failed', 'wrong send failure');
  assert(retained() === 0, 'send failure retained pending entry');
  assert(w.terminations === 0, 'clone failure poisoned usable transport');
}
const next = client.stats(), request = w.posts[w.posts.length - 1];
w.reply({id: request.id, ok: true, value: {requests: 7, bytes: 11}});
assert((await guard(next, 'request after send failure')).requests === 7, 'next request failed');
assert(retained() === 0, 'successful request retained callbacks');
client.close(); client.close();
assert(w.terminations === 1, 'close must terminate once');
const before = w.posts.length;
code(await guard(rejection(client.stats()), 'closed call'), 'closed');
assert(w.posts.length === before, 'closed client posted');
`

const lifecycleOperationFailure = `
const client = await ready(), w = workers[0];
const failed = rejection(client.stats()), request = w.posts[w.posts.length - 1];
w.reply({id: request.id, ok: false, error: {code: 'test_failure', message: 'ordinary failure'}});
code(await guard(failed, 'ordinary failure'), 'test_failure');
assert(retained() === 0 && w.terminations === 0, 'ordinary failure poisoned entry');
const next = client.stats(), last = w.posts[w.posts.length - 1];
w.reply({id: last.id, ok: true, value: {requests: 1, bytes: 2}});
assert((await guard(next, 'ordinary recovery')).bytes === 2, 'entry failed to recover');
client.close();
`

const lifecycleTerminalNotification = `
const client = await ready(), w = workers[0];
await rejectTerminal(client, w, () => w.reply({type: 'terminal',
  error: {code: 'worker_failed', message: 'fixture runtime stopped'}}));
`

const lifecycleEntryMockCleanup = `
} finally {
  for (const w of workers) if (!w.terminations) w.terminate();
  for (const [url, record] of urls) if (!record.revoked) nativeRevoke.call(URL, url);
  globalThis.Map = NativeMap; globalThis.Worker = NativeWorker; WebAssembly.compile = nativeCompile;
  URL.createObjectURL = nativeCreate; URL.revokeObjectURL = nativeRevoke;
}
`

const lifecycleConstructorFailure = `
constructorFailure = true;
const error = await rejection(load());
assert(error === constructorError && compileCalls === 1, 'constructor failure path bypassed');
await Promise.all(blobChecks);
assert(workers.length === 0 && urls.size === 1 && [...urls.values()][0].revoked === 1,
  'constructor failure leaked Blob URL');
`

const lifecycleClosePending = `
const client = await ready(), w = workers[0];
const pending = [rejection(client.stats()), rejection(client.analyseQuery('fish', 'en'))];
assert(retained() === 2, 'close requires two pending requests');
client.close(); client.close();
(await Promise.all(pending)).forEach(e => code(e, 'closed'));
assert(retained() === 0 && w.terminations === 1, 'close retained callbacks or terminated twice');
const before = w.posts.length;
code(await rejection(client.stats()), 'closed');
assert(w.posts.length === before, 'closed client posted');
`

const lifecycleUnknownResponse = `
// Proposed policy: valid unknown ids are ignored; malformed ids are terminal.
const client = await ready(), w = workers[0];
const next = client.stats(), request = w.posts[w.posts.length - 1];
w.reply({id: 999, ok: true, value: {requests: 999}});
w.reply({id: 998, ok: false, error: {code: 'unknown', message: 'unknown reply'}});
assert(retained() === 1 && w.terminations === 0, 'valid unknown reply changed live request');
w.reply({id: request.id, ok: true, value: {requests: 7}});
assert((await next).requests === 7 && retained() === 0, 'live response lost after unknown reply');
client.close();
`

// The source entry and source worker also run together. Normal Go.run return
// permits open; a later export trap rejects every entry promise and terminates.
const lifecycleEntryReactor = `
const NativeWorker = Worker, nativeCompile = WebAssembly.compile;
const nativeCreate = URL.createObjectURL, nativeRevoke = URL.revokeObjectURL;
const workers = [], urls = new Map();
let client, terminalCount = 0;
const fatal = fatalObserver(), checked = (p,label) => fatal.checked(p,label);
try {
  WebAssembly.compile = async bytes => {
    assert(JSON.stringify([...bytes]) === '[0,97,115,109,1,0,0,0]', 'pair compile bytes'); return {};
  };
  URL.createObjectURL = blob => { const url = nativeCreate.call(URL,blob); urls.set(url,0); return url; };
  URL.revokeObjectURL = url => { assert(urls.has(url),'unknown pair URL'); urls.set(url,urls.get(url)+1); nativeRevoke.call(URL,url); };
  globalThis.Worker = class extends NativeWorker {
    constructor(...args) {
      super(...args); workers.push(this); this.terminations = 0; this.posts = [];
      this.addEventListener('error', e => fatal.fail(new Error(e.message)));
      this.addEventListener('messageerror', () => fatal.fail(new Error('pair messageerror')));
      this.addEventListener('message', ({data}) => {
        try {
          assert(!has(data,'fixture'), 'unexpected pair fixture');
          if (data.type === 'terminal') { terminalShape(data); assert(++terminalCount === 1,'duplicate pair terminal'); }
          else responseShape(data,data.id,data.ok === true);
        } catch(error) { fatal.fail(error); }
      });
    }
    postMessage(data,...args) { this.posts.push(data); return super.postMessage(data,...args); }
    terminate() { this.terminations++; super.terminate(); }
  };
  const {start} = await checked(import('/entry.js'),'pair import');
  client = await checked(start({headURL:location.origin+'/head.json',head:{format_major:3},headText:'{}',assetBase:location.origin+'/'}),'pair init');
  assert(JSON.stringify(await client.profiles()) === '["en"]','normal init return');
  assert(workers.length === 1 && urls.size === 1 && [...urls.values()][0] === 1,'pair Blob cleanup');
  const w = workers[0];
  const ordinary = await checked(rejection(client.search('fail',{profile:'en'})),'pair domain error');
  code(ordinary,'test_failure');
  assert((await checked(client.search('recovered',{profile:'en'}),'pair recovery')).total === 0,'pair recovery');
  const failed = rejection(client.search('trap',{profile:'en'}));
  const queued = rejection(client.search('queued',{profile:'en'}));
  (await checked(Promise.all([failed,queued]),'pair terminal calls')).forEach(e => code(e,'worker_failed'));
  assert(terminalCount === 1 && w.terminations === 1,'pair terminal teardown');
  const posts = w.posts.length;
  code(await checked(rejection(client.stats()),'pair future call'),'worker_failed');
  assert(w.posts.length === posts,'pair posted after terminal');
  client.close(); client.close(); assert(w.terminations === 1,'pair close idempotence'); fatal.check();
} finally {
  for (const w of workers) NativeWorker.prototype.terminate.call(w);
  for (const [url,count] of urls) if (!count) nativeRevoke.call(URL,url);
  globalThis.Worker = NativeWorker; WebAssembly.compile = nativeCompile;
  URL.createObjectURL = nativeCreate; URL.revokeObjectURL = nativeRevoke;
}
`
