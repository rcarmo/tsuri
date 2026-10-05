//go:build bdd

package bdd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/internal/clientsrc"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/web"
)

// TestRuntimeDiagnostic is opt-in instrumentation, outside benchmark acceptance.
// Run sequentially: the browser harness globals are shared with TestFeatures.
func TestRuntimeDiagnostic(t *testing.T) {
	corePath := os.Getenv("TSURI_DIAGNOSTIC_CORE")
	if corePath == "" {
		t.Skip("set TSURI_DIAGNOSTIC_CORE to an externally built tsuridiag core")
	}
	reportPath := os.Getenv("TSURI_DIAGNOSTIC_REPORT")
	if reportPath == "" {
		t.Fatal("TSURI_DIAGNOSTIC_REPORT is required")
	}
	report := map[string]any{"schema": "tsuri-runtime-diagnostic-v1", "status": "diagnostic", "complete": false,
		"phase": "preparation", "query_window_limit_ms": 60000, "notes": "Diagnostic sampling/GC adds handles and overhead; fixed yields do not guarantee finalizer completion."}
	save := func() {
		b, err := json.MarshalIndent(report, "", "  ")
		if err == nil {
			err = os.WriteFile(reportPath, append(b, '\n'), 0600)
		}
		if err != nil {
			t.Errorf("write diagnostic report: %v", err)
		}
	}
	save() // Preserve a partial record even when external input validation fails.
	defer save()
	must := func(err error) {
		if err != nil {
			report["error"] = err.Error()
			t.Fatal(err)
		}
	}
	setup := time.Now()
	shimPath := os.Getenv("TSURI_DIAGNOSTIC_EXEC")
	if shimPath == "" {
		must(fmt.Errorf("TSURI_DIAGNOSTIC_EXEC must explicitly name the matching shim (including an installed path)"))
	}
	provenancePath := os.Getenv("TSURI_DIAGNOSTIC_PROVENANCE")
	var provenance struct {
		Command   []string                `json:"command"`
		Toolchain map[string]string       `json:"toolchain"`
		Core      client.Asset            `json:"core"`
		Exec      client.Asset            `json:"exec"`
		Inputs    map[string]client.Asset `json:"inputs"`
	}
	b, err := os.ReadFile(provenancePath)
	must(err)
	must(json.Unmarshal(b, &provenance))
	if len(provenance.Command) == 0 || len(provenance.Toolchain) == 0 || len(provenance.Inputs) == 0 {
		must(fmt.Errorf("external provenance requires command, toolchain and input closure hashes"))
	}
	wantCommand := []string{"tinygo", "build", "-o", corePath, "-target", "wasm", "-opt", "z", "-no-debug", "-scheduler", "asyncify", "-tags", "tsuridiag", "./client/core"}
	if !filepath.IsAbs(corePath) || !reflect.DeepEqual(provenance.Command, wantCommand) {
		must(fmt.Errorf("diagnostic build command must equal %q", wantCommand))
	}
	for _, tool := range []string{"go", "tinygo"} {
		if provenance.Toolchain[tool] == "" {
			must(fmt.Errorf("missing %s toolchain version", tool))
		}
	}
	root, err := filepath.Abs("../..")
	must(err)
	inputs, err := clientsrc.Files(root)
	must(err)
	for _, name := range inputs {
		if _, ok := provenance.Inputs[filepath.Join(root, name)]; !ok {
			must(fmt.Errorf("missing application build input %s", name))
		}
	}
	helperPath := filepath.Join(root, "client/core/diagnostic.go")
	helper, runtimeSource, finalizer, syscallJS, memstats, taskSource := false, false, false, false, false, false
	for path, expected := range provenance.Inputs {
		data, err := os.ReadFile(path)
		must(err)
		if client.AssetOf(data) != expected {
			must(fmt.Errorf("external input digest mismatch: %s", path))
		}
		helper = helper || path == helperPath
		memstats = memstats || filepath.Base(path) == "mstats.go"
		runtimeSource = runtimeSource || filepath.Base(path) == "gc_blocks.go"
		finalizer = finalizer || filepath.Base(path) == "gc_finalizer.go"
		syscallJS = syscallJS || strings.Contains(filepath.ToSlash(path), "/syscall/js/")
		taskSource = taskSource || strings.HasSuffix(filepath.ToSlash(path), "/internal/task/task_asyncify.go")
	}
	if !helper || !runtimeSource || !finalizer || !syscallJS || !memstats || !taskSource {
		must(fmt.Errorf("input closure must include helper, allocator, finalizer, asyncify task and syscall/js sources"))
	}
	files, assets, err := diagnosticAssets(corePath, shimPath, provenance.Core, provenance.Exec)
	must(err)
	report["external_build"] = provenance
	report["external_provenance"] = client.AssetOf(b)
	report["assets"] = assets
	digests := map[string]string{}
	for name, asset := range assets {
		digests[name] = asset.Digest
	}
	report["build_id"] = format.ClientBuildID(digests)
	report["injection_recipe"] = client.AssetOf([]byte(diagnosticOps + diagnosticConsole))
	original, err := client.Source("worker.js")
	must(err)
	report["worker_before"] = client.AssetOf(original)
	// Current source provenance is independent of the externally built binary.
	git := func(args ...string) []byte {
		cmd := exec.Command("git", args...)
		cmd.Dir = "../.."
		out, err := cmd.Output()
		must(err)
		return out
	}
	report["revision"] = strings.TrimSpace(string(git("rev-parse", "HEAD")))
	report["dirty_status"] = string(git("status", "--porcelain"))
	report["diff"] = client.AssetOf(git("diff", "HEAD", "--binary"))
	closure := map[string]client.Asset{}
	for _, name := range strings.Split(string(git("ls-files", "-z", "--cached", "--others", "--exclude-standard")), "\x00") {
		if strings.HasSuffix(name, ".go") || strings.HasPrefix(name, "client/src/") || name == "go.mod" || name == "go.sum" {
			data, err := os.ReadFile(filepath.Join("../..", name))
			must(err)
			closure[name] = client.AssetOf(data)
		}
	}
	report["current_source_closure"] = closure
	var profile benchProfile
	must(readJSONFile("../../docs/decisions/browser-benchmark.json", &profile))
	diagnosticInt := func(name string, fallback, limit int) int {
		value := fallback
		if raw := os.Getenv(name); raw != "" {
			var err error
			value, err = strconv.Atoi(raw)
			must(err)
		}
		if value < 1 || value > limit {
			must(fmt.Errorf("%s must be between 1 and %d", name, limit))
		}
		return value
	}
	pages := diagnosticInt("TSURI_DIAGNOSTIC_PAGES", 1024, 4096)
	repeats := diagnosticInt("TSURI_DIAGNOSTIC_REPEATS", 4, 16)
	gcEach := os.Getenv("TSURI_DIAGNOSTIC_GC_EACH") == "1"
	countOnly := os.Getenv("TSURI_DIAGNOSTIC_COUNT_ONLY") == "1"
	control := os.Getenv("TSURI_DIAGNOSTIC_CONTROL")
	if control != "" && control != "scratch" && control != "noop" && control != "jsnoop" && control != "noopSerial" && control != "serialCheck" {
		must(fmt.Errorf("diagnostic control must be scratch, noop, jsnoop, noopSerial or serialCheck"))
	}
	endpointOnly := os.Getenv("TSURI_DIAGNOSTIC_ENDPOINT_ONLY") == "1"
	if endpointOnly && (gcEach || control == "") {
		must(fmt.Errorf("endpoint-only sampling requires a control and no per-iteration GC"))
	}
	if control != "" {
		countOnly = true
	}
	report["control"], report["count_only"], report["endpoint_only"] = control, countOnly, endpointOnly
	privateLimit := 10
	if !endpointOnly {
		privateLimit += repeats
	}
	if countOnly {
		privateLimit += repeats
	}
	if gcEach {
		privateLimit += 2 * repeats
	}
	report["repeats"], report["gc_each"] = repeats, gcEach
	profile.Corpus.Pages, profile.Corpus.WordsPerPage, profile.Corpus.Vocabulary = pages, 300, 20000
	if profile.Corpus.Seed != 1 {
		must(fmt.Errorf("review changed synthetic seed: %d", profile.Corpus.Seed))
	}
	report["corpus"] = profile.Corpus
	report["query"] = resolveQuery("w:1")
	changes, bytes, err := synthCorpus(profile)
	must(err)
	report["source_bytes"] = bytes
	site, err := publishDiagnosticSite(t.TempDir(), changes, files)
	must(err)
	defer site.close()
	changes = nil
	report["setup_wall_ms"] = float64(time.Since(setup).Microseconds()) / 1000
	report["phase"] = "browser"
	save()
	stopBrowser()
	sharedBrowser, sharedBrowserErr = nil, nil
	browserOnce = sync.Once{}
	defer func() { stopBrowser(); sharedBrowser, sharedBrowserErr = nil, nil; browserOnce = sync.Once{} }()
	startup := time.Now()
	browser, err := theBrowser()
	must(err)
	report["browser_startup_ms"] = float64(time.Since(startup).Microseconds()) / 1000
	report["browser"] = browser.version
	// The query window excludes native setup/browser startup. The invoking Go
	// test timeout bounds the entire run; its expiry may leave a partial report.
	runtimeStart := time.Now()
	deadline := runtimeStart.Add(60 * time.Second)
	// Closing the transport rejects CDP pending calls; kill bounds hung JS too.
	watchdog := time.AfterFunc(time.Until(deadline), func() {
		browser.ws.Close()
		if browser.cmd.Process != nil {
			_ = browser.cmd.Process.Kill()
		}
	})
	defer watchdog.Stop()
	defer func() { report["runtime_wall_ms"] = float64(time.Since(runtimeStart).Microseconds()) / 1000 }()
	pg, err := openPage(site.srv.URL + harnessPath)
	must(err)
	defer pg.close()
	// Each eval returns only a fixed-size scalar record, never result payloads.
	evaluate := func(body string, out any) {
		remaining := time.Until(deadline).Milliseconds()
		if remaining <= 0 {
			must(fmt.Errorf("diagnostic runtime exceeded 60 seconds"))
		}
		script := fmt.Sprintf(`(async()=>{let timer;try{return await Promise.race([(async()=>{%s})(),new Promise((_,reject)=>{timer=setTimeout(()=>{if(window.__diagClose)window.__diagClose();reject(new Error('diagnostic deadline'));},%d);})]);}finally{clearTimeout(timer);}})()`, body, remaining)
		must(pg.eval(script, out))
		site.log.take() // Drain request metadata after every phase.
	}
	defer func() { _ = pg.eval(`if(window.__diagClose)__diagClose();`, nil) }()
	var opened json.RawMessage
	evaluate(fmt.Sprintf("const privateLimit=%d;\n", privateLimit)+diagnosticPageControl+`
 const start=performance.now(); await tsuriLoad('/head.json','/client/');
 return {load_ms:performance.now()-start,sample:await __diagCall('__diagSample')};`, &opened)
	report["open"] = opened
	save()
	queries := make([]struct {
		Results int     `json:"results"`
		Total   int     `json:"total"`
		Search  float64 `json:"search_ms"`
		Data    float64 `json:"data_ms"`
	}, repeats)
	for i := range queries {
		report["phase"] = fmt.Sprintf("query_%d", i+1)
		if control != "" {
			evaluate(fmt.Sprintf(`const start=performance.now();const value=await __diagCall('__diagControl',%s);
 if(value.checksum!==534773760)throw new Error('scratch control checksum');
 return {total:1,results:1,search_ms:performance.now()-start,data_ms:0};`, jsLiteral(control)), &queries[i])
		} else if countOnly {
			evaluate(fmt.Sprintf(`const start=performance.now();const value=await __diagCall('__diagCount',%s);
 return {total:value.total,results:value.total,search_ms:performance.now()-start,data_ms:0};`, jsLiteral(resolveQuery("w:1"))), &queries[i])
		} else {
			evaluate(fmt.Sprintf(`let result=null,data=null;const start=performance.now();
   try {result=await tsuri.search(%s,{profile:'en'});const searched=performance.now();
    if(!result.results.length)throw new Error('broad query returned no hits');
    data=await result.results[0].data();const fetched=performance.now();
    return {results:result.results.length,total:result.total,search_ms:searched-start,data_ms:fetched-searched};
   }finally{data=null;result=null;}`, jsLiteral(resolveQuery("w:1"))), &queries[i])
		}
		q := queries[i]
		if q.Results <= 0 || q.Results > profile.Corpus.Pages || q.Total != q.Results || (i > 0 && q.Results != queries[0].Results) {
			must(fmt.Errorf("query %d returned inconsistent counts: %+v", i, q))
		}
		report["queries"] = queries
		save()
		if endpointOnly {
			continue
		}
		var sample json.RawMessage
		evaluate(`return await __diagCall('__diagSample');`, &sample)
		report[fmt.Sprintf("after_drop_%d", i+1)] = append(json.RawMessage(nil), sample...)
		save()
		if gcEach {
			evaluate(`return await __diagCall('__diagGC');`, nil)
			evaluate(`return await __diagCall('__diagSample',true);`, &sample)
			report[fmt.Sprintf("after_query_gc_%d", i+1)] = append(json.RawMessage(nil), sample...)
			save()
		}
	}
	for i := 1; i <= 2; i++ {
		report["phase"] = fmt.Sprintf("forced_gc_%d", i)
		evaluate(`return await __diagCall('__diagGC');`, nil)
		var sample json.RawMessage
		evaluate(`return await __diagCall('__diagSample',true);`, &sample)
		report[fmt.Sprintf("after_gc_yield_%d", i)] = sample
		save()
	}
	evaluate(`return await __diagCall('__diagDrop');`, nil)
	for i := 1; i <= 2; i++ {
		report["phase"] = fmt.Sprintf("drop_engine_gc_%d", i)
		evaluate(`return await __diagCall('__diagGC');`, nil)
		var sample json.RawMessage
		evaluate(`return await __diagCall('__diagSample',true);`, &sample)
		report[fmt.Sprintf("after_engine_drop_gc_%d", i)] = sample
		save()
	}
	var transport json.RawMessage
	evaluate(`return __diagClose(true);`, &transport)
	report["transport"] = transport
	report["phase"], report["complete"] = "closed", true
}

// Keep release publication untouched; publish and verify a new client closure.
func publishDiagnosticSite(tmp string, changes []build.Change, files []format.ClientFile) (*clientSite, error) {
	s := &clientSite{store: state.DirStore{Dir: filepath.Join(tmp, "private")}, out: filepath.Join(tmp, "public")}
	sink := build.MemorySink{}
	plan, err := build.PrepareStore(context.Background(), s.store, "runtime-diagnostic", state.Options{}, changes, sink, build.WithClient(files))
	if err != nil {
		return nil, err
	}
	receipt, _, err := publish.Publish(context.Background(), s.store, &publish.LocalHost{Dir: s.out}, plan, sink, publish.Options{})
	if err != nil {
		return nil, err
	}
	if err = s.store.Commit(receipt); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc(harnessPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(harness())
	})
	mux.Handle("/", web.Handler(s.out))
	s.srv = httptest.NewServer(s.log.wrap(mux))
	return s, nil
}

func diagnosticAssets(core, shim string, coreExpected, shimExpected client.Asset) ([]format.ClientFile, map[string]client.Asset, error) {
	bodies := map[string][]byte{}
	for name, path := range map[string]string{"core.wasm": core, "wasm_exec.js": shim} {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		bodies[name] = b
	}
	if client.AssetOf(bodies["core.wasm"]) != coreExpected || client.AssetOf(bodies["wasm_exec.js"]) != shimExpected {
		return nil, nil, fmt.Errorf("supplied core/shim digest mismatch")
	}
	worker, err := client.Source("worker.js")
	if err != nil {
		return nil, nil, err
	}
	text := string(worker)
	for _, replacement := range [][2]string{
		{"const go = new Go();", diagnosticConsole + "const go = new Go(); globalThis.__diagGo = go;"},
		{"    search: (text, opts) => globalThis.tsuriCore.search(text, opts),", diagnosticOps + "    search: (text, opts) => globalThis.tsuriCore.search(text, opts),"},
	} {
		if strings.Count(text, replacement[0]) != 1 {
			return nil, nil, fmt.Errorf("diagnostic worker anchor changed: %q", replacement[0])
		}
		text = strings.Replace(text, replacement[0], replacement[1], 1)
	}
	bodies["worker.js"] = []byte(text)
	assets := map[string]client.Asset{}
	for name, b := range bodies {
		assets[name] = client.AssetOf(b)
	}
	bodies["tsuri.js"], err = client.AssembleEntry(assets)
	if err != nil {
		return nil, nil, err
	}
	assets["tsuri.js"] = client.AssetOf(bodies["tsuri.js"])
	var files []format.ClientFile
	for _, name := range format.ClientNames {
		files = append(files, format.ClientFile{Name: name, Data: bodies[name]})
	}
	return files, assets, nil
}

// Bound captured runtime output; installed non-tracing cores produce no edges.
const diagnosticConsole = `
      let diagnosticEdges = [], diagnosticOverflow = false, diagnosticCycle = null, diagnosticComplete = false;
      let diagnosticActive = false, diagnosticInvalid = false, diagnosticInvalidRecord = null;
      const diagnosticLog = console.log.bind(console);
      console.log = (...args) => {
        if(args.length !== 1 || typeof args[0] !== 'string' || !args[0].startsWith('tsuri-gc-')) return diagnosticLog(...args);
        const fields = args[0].trim().split(/\s+/);
        const pattern = fields[0] === 'tsuri-gc-edge' ? /^0x[0-9a-f]{8}$/ : /^(0|[1-9][0-9]*)$/;
        const values = fields.slice(1).map((x,i) => fields[0] === 'tsuri-gc-edge' && i === 0 && x === 'nil' ? '0x00000000' : x);
        const valid = values.every(x => pattern.test(x) && Number.isSafeInteger(Number(x)) && Number(x) <= 0xffffffff);
        const numbers = values.map(Number);
        const invalid = () => {
          if(!diagnosticInvalid) diagnosticInvalidRecord = {line:args[0].slice(0,160),cycle:diagnosticCycle,active:diagnosticActive,edges:diagnosticEdges.length};
          diagnosticInvalid = true; diagnosticComplete = false;
        };
        if(!valid) { invalid(); return; }
        if(fields[0] === 'tsuri-gc-begin' && fields.length === 2 && numbers[0] > 0) {
          if(diagnosticActive || (diagnosticCycle !== null && numbers[0] <= diagnosticCycle)) { invalid(); return; }
          diagnosticEdges = []; diagnosticOverflow = false; diagnosticComplete = false; diagnosticActive = true;
          diagnosticCycle = numbers[0];
        } else if(fields[0] === 'tsuri-gc-edge' && fields.length === 4 && diagnosticActive) {
          if(numbers[1] >= numbers[2] || diagnosticEdges.length >= 2048) { invalid(); return; }
          diagnosticEdges.push(numbers);
        } else if(fields[0] === 'tsuri-gc-end' && fields.length === 2 && diagnosticActive && numbers[0] <= 2049) {
          const count = numbers[0];
          diagnosticActive = false;
          diagnosticOverflow = count > 2048;
          if(Math.min(count,2048) !== diagnosticEdges.length) { invalid(); return; }
          diagnosticComplete = !diagnosticInvalid && !diagnosticOverflow;
        } else invalid();
      };
      globalThis.__diagEdges = () => ({cycle:diagnosticCycle,edges:diagnosticEdges.slice(),overflow:diagnosticOverflow,complete:diagnosticComplete,invalid:diagnosticInvalid,invalidRecord:diagnosticInvalidRecord});
`

const diagnosticOps = `    async __diagSample(yieldTurn = false) {
      if (yieldTurn) await new Promise(resolve => setTimeout(resolve, 0));
      const go = globalThis.__diagGo;
      if (terminal || !memory || !globalThis.tsuriCore || typeof globalThis.tsuriDiagnostic !== 'function' ||
          !go || !(go._ids instanceof Map) || !Array.isArray(go._values) || !Array.isArray(go._goRefCounts))
        throw fail('diagnostic_unavailable', 'diagnostic helper/runtime tables unavailable');
      const safe = n => Number.isSafeInteger(n) && n >= 0;
      let refs = 0, positive = 0;
      for (const n of go._goRefCounts) if (Number.isFinite(n) && n > 0) {
        if (!safe(n) || !safe(refs + n)) throw fail('diagnostic_invalid', 'unsafe reference count');
        refs += n; positive++;
      }
      const ids = go._ids.size, values = go._values.length;
      const pool = Array.isArray(go._idPool) ? go._idPool.length : null;
      if (![ids,values,positive,refs].every(safe) || (pool !== null && !safe(pool)))
        throw fail('diagnostic_invalid', 'unsafe runtime counter');
      const heap = globalThis.tsuriDiagnostic('sample');
      for (const key of ['HeapAlloc','HeapObjects','HeapSys','HeapIdle','HeapInuse','TotalAlloc','Mallocs','Frees','NumGC'])
        if (!heap || !safe(heap[key])) throw fail('diagnostic_invalid', 'missing/unsafe heap field '+key);
      const cache = globalThis.tsuriDiagnostic('cache');
      if(!cache || typeof cache.present !== 'boolean') throw fail('diagnostic_invalid','cache sample unavailable');
      const trace = globalThis.__diagEdges();
      if(trace.invalid) throw fail('diagnostic_invalid','malformed runtime edge trace: '+JSON.stringify(trace.invalidRecord));
      trace.matchesHeapCycle = trace.cycle === heap.NumGC;
      return {stats:await ops.stats(),heap,cache,trace,ids,values,idPool:pool,positiveRefs:positive,refTotal:refs};
    },
    async __diagControl(action) {
      if(!['scratch','noop','jsnoop','noopSerial','serialCheck'].includes(action)) throw fail('diagnostic_invalid','invalid control');
      if(action === 'jsnoop') return {checksum:534773760};
      if(typeof globalThis.tsuriDiagnostic !== 'function') throw fail('diagnostic_unavailable','helper unavailable');
      if(action === 'serialCheck') {
        const call = name => globalThis.tsuriDiagnostic(name);
        const expectError = async (name,code,message) => {
          let caught;
          try { await call(name); } catch(e) { caught = e; }
          if(!caught || caught.code !== code || (message && caught.message !== message)) throw fail('diagnostic_invalid','expected rejection: '+name+'; actual '+String(caught?.code).slice(0,80)+': '+String(caught?.message).slice(0,160));
        };
        const success = async () => {
          const value = JSON.parse(await call('noopSerial'));
          if(value.checksum !== 534773760) throw fail('diagnostic_invalid','serial result mismatch');
        };
        await success();
        await expectError('serialError','diagnostic_expected','diagnostic_expected: expected diagnostic error');
        await success();
        await expectError('serialMarshalError','failed');
        await success();
        const held = call('serialHold');
        const observed = Promise.resolve(held).then(value=>({value}),error=>({error}));
        try { await expectError('noopSerial','diagnostic_busy','diagnostic_busy: diagnostic runner occupied'); }
        finally { const released=call('serialRelease'); if(released !== true && released !== 1) throw fail('diagnostic_invalid','release failed'); }
        const result = await observed;
        if(result.error || JSON.parse(result.value).checksum !== 534773760) throw fail('diagnostic_invalid','held operation failed');
        await success();
        return {checksum:534773760};
      }
      return JSON.parse(await globalThis.tsuriDiagnostic(action));
    },
    async __diagCount(text) {
      if(typeof text !== 'string' || typeof globalThis.tsuriDiagnostic !== 'function') throw fail('diagnostic_invalid','count arguments/helper');
      const result = JSON.parse(await globalThis.tsuriDiagnostic('count',text));
      if(!result || !Number.isSafeInteger(result.total) || result.total < 0) throw fail('diagnostic_invalid','invalid count');
      return result;
    },
    async __diagDrop() {
      if(typeof globalThis.tsuriDiagnostic !== 'function') throw fail('diagnostic_unavailable','helper unavailable');
      const acknowledgement = globalThis.tsuriDiagnostic('drop');
      if (acknowledgement !== true && acknowledgement !== 1) throw fail('diagnostic_invalid', 'invalid drop acknowledgement');
      return acknowledgement;
    },
    async __diagGC() {
      if (terminal || !memory || !globalThis.tsuriCore || !globalThis.__diagGo ||
          typeof globalThis.tsuriDiagnostic !== 'function') throw fail('diagnostic_unavailable','helper unavailable');
      await new Promise(resolve => setTimeout(resolve, 0));
      const acknowledgement = globalThis.tsuriDiagnostic('gc');
      if (acknowledgement !== true && acknowledgement !== 1) throw fail('diagnostic_invalid','invalid GC acknowledgement');
      return acknowledgement;
    },
`

const diagnosticPageControl = `
 const NativeWorker=globalThis.Worker;
 let worker=null,next=2**52,terminal=null;
 let posts=0,replies=0,terminations=0,privateDone=0;
 const normal=new Set(),pending=new Map();
 const shape=e=>e&&typeof e.code==='string'&&e.code.length&&typeof e.message==='string'&&e.message.length;
 const stop=e=>{terminal=terminal||e;for(const p of pending.values()){clearTimeout(p.timer);p.reject(terminal);}pending.clear();};
 const onError=e=>stop(new Error(e.message||'diagnostic worker error'));
 const onMessage=e=>{
  const m=e.data;
  if(m&&m.type==='terminal'){stop(shape(m.error)?new Error(m.error.message):new Error('invalid terminal'));return;}
  if(!m||!Number.isSafeInteger(m.id))return;
  if(m.id<2**52){if(!normal.delete(m.id)){stop(new Error('unexpected normal reply'));return;}replies++;return;}
  const p=pending.get(m.id);if(!p){stop(new Error('unexpected private reply'));return;}
  const keys=Object.keys(m).sort().join(',');
  if((m.ok===true&&keys!=='id,ok,value')||(m.ok===false&&(keys!=='error,id,ok'||!shape(m.error)))||typeof m.ok!=='boolean'){
   stop(new Error('invalid private reply'));return;
  }
  pending.delete(m.id);clearTimeout(p.timer);
  if(m.ok){privateDone++;p.resolve(m.value);}else p.reject(new Error(m.error.message));
 };
 globalThis.Worker=function(...args){
  if(worker)throw new Error('diagnostic expects exactly one worker');
  worker=new NativeWorker(...args);
  const post=worker.postMessage.bind(worker),terminate=worker.terminate.bind(worker);
  worker.terminate=()=>{if(!terminations){terminations++;terminate();}};
  worker.postMessage=(m,...rest)=>{
   if(!Number.isSafeInteger(m.id)||m.id<=0)throw new Error('invalid request id');
   if(m.id<2**52){if(posts>=1000||normal.has(m.id))throw new Error('normal call bound');normal.add(m.id);posts++;}
   try{return post(m,...rest);}catch(e){normal.delete(m.id);throw e;}
  };
  worker.addEventListener('message',onMessage);worker.addEventListener('error',onError);worker.addEventListener('messageerror',onError);
  return worker;
 };
 globalThis.Worker.prototype=NativeWorker.prototype;
 window.__diagCall=(op,...args)=>new Promise((resolve,reject)=>{
  if(terminal||!worker)return reject(terminal||new Error('no diagnostic worker'));
  if(!['__diagSample','__diagGC','__diagDrop','__diagCount','__diagControl'].includes(op)||pending.size||next>=2**52+privateLimit)return reject(new Error('private call bound exceeded'));
  const id=next++;
  const timer=setTimeout(()=>stop(new Error('private operation timeout')),10000);
  pending.set(id,{resolve,reject,timer});
  try{worker.postMessage({id,op,args});}catch(e){stop(e);}
 });
 window.__diagClose=(verify=false)=>{
  const error=terminal;
  const outstanding=normal.size+pending.size;
  stop(new Error('diagnostic teardown'));
  try {if(window.tsuri)window.tsuri.close();}
  finally {
   window.tsuri=null;
   if(worker){worker.removeEventListener('message',onMessage);worker.removeEventListener('error',onError);worker.removeEventListener('messageerror',onError);worker.terminate();worker=null;}
   globalThis.Worker=NativeWorker;delete window.__diagCall;delete window.__diagClose;
  }
  if(verify&&(error||outstanding||posts!==replies||privateDone!==privateLimit||terminations!==1))throw error||new Error('incomplete diagnostic transport');
  return {posts,replies,outstanding,privateDone,terminations};
 };
`
