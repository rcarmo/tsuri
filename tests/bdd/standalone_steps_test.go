//go:build bdd

package bdd

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/cucumber/godog"
)

// standaloneWorld builds the CLI from the checkout's tracked files with a
// minimal environment, indexes the example site, serves only the output
// and searches it in the browser (SC-001).
type standaloneWorld struct {
	stepState
	root                         string
	tmp                          string
	src                          string // copy of the checkout
	home                         string
	bin                          string
	state                        string
	out                          string
	goExe, tinygoExe, wasmOptExe string
	env                          []string
	serve                        *exec.Cmd
	proxy                        *httptest.Server
	log                          requestLog
	page                         *page
	result                       struct {
		State string   `json:"state"`
		Links []string `json:"links"`
	}
}

func (w *standaloneWorld) checkout() error {
	var err error
	if w.tmp, err = os.MkdirTemp("", "tsuri-standalone-"); err != nil {
		return err
	}
	w.src = filepath.Join(w.tmp, "src")
	list, err := exec.Command("git", "-C", w.root, "ls-files", "-co", "--exclude-standard", "-z").Output()
	if err != nil {
		return fmt.Errorf("git ls-files: %w", err)
	}
	for _, rel := range strings.Split(strings.TrimRight(string(list), "\x00"), "\x00") {
		from := filepath.Join(w.root, rel)
		info, err := os.Lstat(from)
		if os.IsNotExist(err) {
			continue // deleted in the working tree
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("tracked file %s is not a regular file", rel)
		}
		b, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		to := filepath.Join(w.src, rel)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(to, b, info.Mode().Perm()); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(w.src, "examples", "site", "index.html")); err != nil {
		return fmt.Errorf("the checkout has no example corpus: %w", err)
	}
	return nil
}

// noPrivate gives the commands a fresh home and only the Go settings the
// build needs: no credentials, tokens or other checkouts.
func (w *standaloneWorld) noPrivate() error {
	w.home = filepath.Join(w.tmp, "home")
	if err := os.MkdirAll(w.home, 0o700); err != nil {
		return err
	}
	var err error
	if w.goExe, err = exec.LookPath("go"); err != nil {
		return err
	}
	w.tinygoExe, _ = exec.LookPath("tinygo")
	w.wasmOptExe, _ = exec.LookPath("wasm-opt")
	cache, err := exec.Command(w.goExe, "env", "GOCACHE", "GOMODCACHE").Output()
	if err != nil {
		return err
	}
	dirs := strings.Fields(string(cache))
	if len(dirs) != 2 {
		return fmt.Errorf("go env: %q", cache)
	}
	w.env = []string{"HOME=" + w.home, "GOCACHE=" + dirs[0], "GOMODCACHE=" + dirs[1],
		"GOPROXY=off", "GOFLAGS=-mod=readonly", "GOTOOLCHAIN=local", "GONOSUMDB=", "GOPRIVATE="}
	return nil
}

// isolated disables Cgo and empties PATH, so no Pagefind, Rust or Node
// executable can run.
func (w *standaloneWorld) isolated() error {
	w.env = append(w.env, "CGO_ENABLED=0", "PATH=")
	return nil
}

func (w *standaloneWorld) run(dir string, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, w.env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("%s %v: %v: %s", filepath.Base(name), args, err, stderr.Bytes())
	}
	return out, nil
}

func (w *standaloneWorld) checkClient() error {
	baseEnv := w.env
	defer func() { w.env = baseEnv }()
	w.env = append([]string(nil), baseEnv...)
	if w.tinygoExe == "" || w.wasmOptExe == "" {
		// TestDistIsCurrent runs go list to resolve the build inputs.
		w.env = append(w.env, "PATH="+filepath.Dir(w.goExe))
		_, err := w.run(w.src, w.goExe, "test", "./client", "-run", "^Test(FilesMatchProvenance|DistIsCurrent)$")
		return err
	}
	// Rebuild the client in the disposable checkout when both tools are available.
	clientScratch := filepath.Join(w.tmp, "client-build")
	if err := os.MkdirAll(clientScratch, 0o700); err != nil {
		return err
	}
	tinygoCache := os.Getenv("TINYGOCACHE")
	if tinygoCache == "" {
		tinygoCache = filepath.Join(w.tmp, "tinygo-cache")
	}
	w.env = append(w.env,
		"TSURI_HARNESS=client",
		"TSURI_SCRATCH_DIR="+clientScratch,
		"TINYGO="+w.tinygoExe,
		"WASM_OPT="+w.wasmOptExe,
		"TINYGOCACHE="+tinygoCache,
		"PATH="+strings.Join([]string{filepath.Dir(w.goExe), filepath.Dir(w.tinygoExe), filepath.Dir(w.wasmOptExe)}, string(os.PathListSeparator)),
	)
	_, err := w.run(w.src, w.goExe, "run", "./cmd/client-build")
	return err
}

func (w *standaloneWorld) buildAndIndex() error {
	if err := w.checkClient(); err != nil {
		return err
	}
	w.bin = filepath.Join(w.tmp, "bin", "tsuri")
	if _, err := w.run(w.src, w.goExe, "build", "-o", w.bin, "./cmd/tsuri"); err != nil {
		return err
	}
	info, err := w.run(w.src, w.goExe, "version", "-m", w.bin)
	if err != nil {
		return err
	}
	if !strings.Contains(string(info), "CGO_ENABLED=0") {
		return fmt.Errorf("the CLI was not built with Cgo disabled:\n%s", info)
	}
	w.state, w.out = filepath.Join(w.tmp, "state"), filepath.Join(w.tmp, "public")
	_, err = w.run(w.tmp, w.bin, "prepare", "--state", w.state, "--index-dir", w.out, "--site", filepath.Join(w.src, "examples", "site"), "--complete")
	return err
}

func (w *standaloneWorld) publish() error {
	_, err := w.run(w.tmp, w.bin, "publish", "--state", w.state, "--index-dir", w.out)
	return err
}

func (w *standaloneWorld) serveOutput() error {
	w.serve = exec.Command(w.bin, "serve", "--index-dir", w.out, "--addr", "127.0.0.1:0")
	w.serve.Dir, w.serve.Env = w.tmp, w.env
	stdout, err := w.serve.StdoutPipe()
	if err != nil {
		return err
	}
	if err := w.serve.Start(); err != nil {
		return err
	}
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(stdout).ReadString('\n')
		line <- s
		io.Copy(io.Discard, stdout)
	}()
	var listening struct {
		Listening string `json:"listening"`
	}
	select {
	case s := <-line:
		if err := json.Unmarshal([]byte(s), &listening); err != nil || listening.Listening == "" {
			return fmt.Errorf("serve printed %q", s)
		}
	case <-time.After(10 * time.Second):
		return fmt.Errorf("serve did not start")
	}
	target, err := url.Parse(listening.Listening)
	if err != nil {
		return err
	}
	w.proxy = httptest.NewServer(w.log.wrap(httputil.NewSingleHostReverseProxy(target)))
	return nil
}

const previewSearchJS = `(async () => {
  const q = document.getElementById('q');
  q.value = %s;
  q.dispatchEvent(new Event('input', { bubbles: true }));
  const list = document.getElementById('results');
  for (let i = 0; i < 400 && list.dataset.state !== 'done' && list.dataset.state !== 'error'; i++) {
    await new Promise(r => setTimeout(r, 50));
  }
  return { state: list.dataset.state || '',
    links: Array.from(list.querySelectorAll(':scope > li > a')).map(a => a.getAttribute('href')) };
})()`

func (w *standaloneWorld) query(text string) error {
	if err := w.ready("A-SC001-001"); err != nil {
		return err
	}
	var err error
	if w.page, err = openPage(w.proxy.URL + "/"); err != nil {
		return fmt.Errorf("A-SC001-001 preview page: %v", err)
	}
	if err := w.page.eval(fmt.Sprintf(previewSearchJS, jsLiteral(text)), &w.result); err != nil {
		return fmt.Errorf("A-SC001-001 browser query: %v", err)
	}
	if w.result.State != "done" || len(w.result.Links) == 0 || w.result.Links[0] != "/" {
		return fmt.Errorf("A-SC001-001 query %q: state %q, links %v, want / first", text, w.result.State, w.result.Links)
	}
	return nil
}

func (w *standaloneWorld) static() error {
	if err := w.ready("A-SC001-002"); err != nil {
		return err
	}
	time.Sleep(100 * time.Millisecond)
	entries := w.log.takeEntries()
	if len(entries) == 0 {
		return fmt.Errorf("A-SC001-002 no request was recorded")
	}
	for _, e := range entries {
		method, uri, _ := strings.Cut(e.Line, " ")
		u, err := url.Parse(uri)
		if method != "GET" || err != nil || u.RawQuery != "" {
			return fmt.Errorf("A-SC001-002 request %q is not a plain GET", e.Line)
		}
		if e.Status != http.StatusOK {
			if u.Path == "/favicon.ico" && e.Status == http.StatusNotFound {
				continue
			}
			return fmt.Errorf("A-SC001-002 %s answered %d", e.Line, e.Status)
		}
		if u.Path == "/" {
			continue
		}
		info, err := os.Stat(filepath.Join(w.out, filepath.FromSlash(strings.TrimPrefix(u.Path, "/"))))
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("A-SC001-002 %s is not a published file", e.Line)
		}
	}
	return nil
}

func (w *standaloneWorld) private() error {
	if err := w.ready("A-SC001-003"); err != nil {
		return err
	}
	secrets := []string{w.tmp, w.state, w.src, w.home}
	err := filepath.WalkDir(w.out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name := strings.ToLower(d.Name())
		for _, bad := range []string{"receipt", "state", "plan", "staged", "lock", "journal"} {
			if strings.Contains(name, bad) {
				return fmt.Errorf("A-SC001-003 output file %s", p)
			}
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.HasSuffix(p, ".gz") {
			zr, err := gzip.NewReader(bytes.NewReader(b))
			if err != nil {
				return err
			}
			if b, err = io.ReadAll(zr); err != nil {
				return err
			}
		}
		for _, s := range secrets {
			if bytes.Contains(b, []byte(s)) {
				return fmt.Errorf("A-SC001-003 %s contains the private path %s", p, s)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	probes := []string{"/state.json", "/staged/plan.json", "/receipts/", "/cli.lock", "/../state", "/.tsuri-state/"}
	filepath.WalkDir(w.state, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(w.state, p)
			probes = append(probes, "/"+filepath.ToSlash(rel))
		}
		return nil
	})
	for _, p := range probes {
		resp, err := http.Get(w.proxy.URL + p)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			return fmt.Errorf("A-SC001-003 %s answered %d", p, resp.StatusCode)
		}
	}
	return nil
}

func (w *standaloneWorld) cleanup() {
	if w.page != nil {
		w.page.close()
	}
	if w.proxy != nil {
		w.proxy.Close()
	}
	if w.serve != nil && w.serve.Process != nil {
		w.serve.Process.Kill()
		w.serve.Wait()
	}
	if w.tmp != "" {
		os.RemoveAll(w.tmp)
	}
}

func initializeStandaloneSteps(ctx *godog.ScenarioContext, root string) {
	abs, _ := filepath.Abs(root)
	w := &standaloneWorld{root: abs}
	ctx.After(func(c context.Context, _ *godog.Scenario, err error) (context.Context, error) {
		w.cleanup()
		return c, nil
	})
	ctx.Step(`^a clean tagged Tsuri checkout with its public example corpus$`, w.prep(w.checkout))
	ctx.Step(`^no external application checkout or production credentials are available$`, w.prep(w.noPrivate))
	ctx.Step(`^Cgo is disabled and external Pagefind, Rust and Node executables are unavailable during indexing$`, w.prep(w.isolated))
	ctx.Step(`^I build the documented CLI and index the example into a new private state and public output$`, w.prep(w.buildAndIndex))
	ctx.Step(`^I publish the prepared generation using the documented local-filesystem publisher$`, w.prep(w.publish))
	ctx.Step(`^I serve only the public output over HTTP$`, w.prep(w.serveOutput))
	ctx.Step(`^the browser query "([^"]+)" returns the fixture's expected document$`, w.query)
	ctx.Step(`^the output is searchable without a search API server$`, w.static)
	ctx.Step(`^no private state, source path or publication receipt is served$`, w.private)
}
