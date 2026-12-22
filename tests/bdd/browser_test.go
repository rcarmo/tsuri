//go:build bdd

package bdd

// A minimal Chrome DevTools Protocol driver for the browser scenarios. It
// starts one headless Chromium per test run and gives every page its own
// browser context, so each scenario starts with an empty cache.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// jsLiteral returns v as a JavaScript expression.
func jsLiteral(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// findChrome returns a headless Chromium executable: TSURI_CHROME, a
// Playwright browser directory, or a browser on PATH.
func findChrome() (string, error) {
	if c := os.Getenv("TSURI_CHROME"); c != "" {
		return c, nil
	}
	var roots []string
	if r := os.Getenv("PLAYWRIGHT_BROWSERS_PATH"); r != "" {
		roots = append(roots, r)
	}
	if h, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(h, ".cache", "ms-playwright"))
	}
	roots = append(roots, "/ms-playwright")
	for _, r := range roots {
		for _, pattern := range []string{"chromium_headless_shell-*/chrome-headless-shell-linux*/chrome-headless-shell", "chromium-*/chrome-linux*/chrome"} {
			found, _ := filepath.Glob(filepath.Join(r, pattern))
			sort.Sort(sort.Reverse(sort.StringSlice(found)))
			if len(found) > 0 {
				return found[0], nil
			}
		}
	}
	for _, name := range []string{"chrome-headless-shell", "chromium", "chromium-browser", "google-chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no headless Chromium: set TSURI_CHROME or PLAYWRIGHT_BROWSERS_PATH")
}

type cdpMessage struct {
	ID        int             `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    any             `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type browser struct {
	cmd     *exec.Cmd
	dir     string
	ws      *websocket.Conn
	version string

	mu      sync.Mutex
	next    int
	pending map[int]chan cdpMessage
}

var (
	sharedBrowser    *browser
	sharedBrowserErr error
	browserOnce      sync.Once
)

// theBrowser starts the shared browser on first use.
func theBrowser() (*browser, error) {
	browserOnce.Do(func() { sharedBrowser, sharedBrowserErr = startBrowser() })
	return sharedBrowser, sharedBrowserErr
}

func stopBrowser() {
	if sharedBrowser != nil {
		sharedBrowser.close()
	}
}

func startBrowser() (*browser, error) {
	exe, err := findChrome()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "tsuri-chrome-")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "--headless", "--no-sandbox", "--disable-gpu", "--no-first-run",
		"--disable-background-networking", "--enable-precise-memory-info",
		"--enable-blink-features=ForceEagerMeasureMemory", "--remote-debugging-port=0", "--remote-allow-origins=*", "--user-data-dir="+dir, "about:blank")
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	b := &browser{cmd: cmd, dir: dir, pending: map[int]chan cdpMessage{}}
	var port []byte
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		port, err = os.ReadFile(filepath.Join(dir, "DevToolsActivePort"))
		if err == nil && strings.Count(string(port), "\n") >= 1 {
			break
		}
		if time.Now().After(deadline) {
			b.close()
			return nil, fmt.Errorf("browser %s did not start", exe)
		}
	}
	lines := strings.SplitN(strings.TrimSpace(string(port)), "\n", 2)
	if len(lines) != 2 {
		b.close()
		return nil, fmt.Errorf("DevToolsActivePort %q", port)
	}
	b.ws, err = websocket.Dial("ws://127.0.0.1:"+lines[0]+lines[1], "", "http://127.0.0.1/")
	if err != nil {
		b.close()
		return nil, err
	}
	b.ws.MaxPayloadBytes = 64 << 20
	go b.read()
	var v struct {
		Product string `json:"product"`
	}
	if err := b.call("", "Browser.getVersion", nil, &v); err != nil {
		b.close()
		return nil, err
	}
	b.version = v.Product
	return b, nil
}

func (b *browser) read() {
	for {
		var raw string
		if err := websocket.Message.Receive(b.ws, &raw); err != nil {
			b.mu.Lock()
			for id, ch := range b.pending {
				close(ch)
				delete(b.pending, id)
			}
			b.mu.Unlock()
			return
		}
		var m cdpMessage
		if json.Unmarshal([]byte(raw), &m) != nil || m.ID == 0 {
			continue // events are not used
		}
		b.mu.Lock()
		ch := b.pending[m.ID]
		delete(b.pending, m.ID)
		b.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	}
}

func (b *browser) call(session, method string, params, result any) error {
	b.mu.Lock()
	b.next++
	id := b.next
	ch := make(chan cdpMessage, 1)
	b.pending[id] = ch
	b.mu.Unlock()
	msg, _ := json.Marshal(cdpMessage{ID: id, Method: method, Params: params, SessionID: session})
	if err := websocket.Message.Send(b.ws, string(msg)); err != nil {
		return err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return fmt.Errorf("%s: browser connection closed", method)
		}
		if m.Error != nil {
			return fmt.Errorf("%s: %s", method, m.Error.Message)
		}
		if result != nil {
			return json.Unmarshal(m.Result, result)
		}
		return nil
	case <-time.After(120 * time.Second):
		return fmt.Errorf("%s: no reply", method)
	}
}

func (b *browser) close() {
	if b.ws != nil {
		b.ws.Close()
	}
	if b.cmd.Process != nil {
		b.cmd.Process.Kill()
		b.cmd.Wait()
	}
	os.RemoveAll(b.dir)
}

// page is one tab in its own browser context.
type page struct {
	b       *browser
	context string
	session string
}

// openPage opens url in a new browser context and waits for its load.
func openPage(url string) (*page, error) {
	b, err := theBrowser()
	if err != nil {
		return nil, err
	}
	p := &page{b: b}
	var ctxRes struct {
		BrowserContextID string `json:"browserContextId"`
	}
	if err := b.call("", "Target.createBrowserContext", map[string]any{"disposeOnDetach": true}, &ctxRes); err != nil {
		return nil, err
	}
	p.context = ctxRes.BrowserContextID
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := b.call("", "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": p.context}, &target); err != nil {
		p.close()
		return nil, err
	}
	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := b.call("", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &att); err != nil {
		p.close()
		return nil, err
	}
	p.session = att.SessionID
	if err := b.call(p.session, "Page.navigate", map[string]any{"url": url}, nil); err != nil {
		p.close()
		return nil, err
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var state string
		if err := p.eval(`document.readyState`, &state); err == nil && state == "complete" {
			var href string
			if err := p.eval(`location.href`, &href); err == nil && href != "about:blank" {
				return p, nil
			}
		}
		if time.Now().After(deadline) {
			p.close()
			return nil, fmt.Errorf("page %s did not load", url)
		}
	}
}

// jsError is a rejected promise or thrown exception in the page.
type jsError struct{ text string }

func (e *jsError) Error() string { return "page: " + e.text }

// eval evaluates expression in the page, awaiting a promise, and decodes
// its JSON value into out.
func (p *page) eval(expression string, out any) error {
	var res struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string          `json:"description"`
				Value       json.RawMessage `json:"value"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	err := p.b.call(p.session, "Runtime.evaluate", map[string]any{
		"expression": expression, "awaitPromise": true, "returnByValue": true,
	}, &res)
	if err != nil {
		return err
	}
	if d := res.ExceptionDetails; d != nil {
		text := d.Exception.Description
		if text == "" && len(d.Exception.Value) > 0 {
			text = string(d.Exception.Value)
		}
		if text == "" {
			text = d.Text
		}
		return &jsError{text}
	}
	if out == nil {
		return nil
	}
	if len(res.Result.Value) == 0 {
		return json.Unmarshal([]byte("null"), out)
	}
	return json.Unmarshal(res.Result.Value, out)
}

func (p *page) close() {
	if p.context != "" {
		p.b.call("", "Target.disposeBrowserContext", map[string]any{"browserContextId": p.context}, nil)
	}
}

// requestLog records the requests a test server receives, with their
// status and response body bytes.
type requestLog struct {
	mu      sync.Mutex
	entries []*loggedRequest
}

type loggedRequest struct {
	Line   string
	Status int
	Bytes  int
}

type countingWriter struct {
	http.ResponseWriter
	status, bytes int
}

func (c *countingWriter) WriteHeader(s int) {
	if c.status == 0 {
		c.status = s
	}
	c.ResponseWriter.WriteHeader(s)
}

func (c *countingWriter) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	n, err := c.ResponseWriter.Write(b)
	c.bytes += n
	return n, err
}

func (l *requestLog) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Log before serving, so a response the page has seen is logged.
		e := &loggedRequest{Line: r.Method + " " + r.URL.RequestURI()}
		l.mu.Lock()
		l.entries = append(l.entries, e)
		l.mu.Unlock()
		cw := &countingWriter{ResponseWriter: w}
		h.ServeHTTP(cw, r)
		if cw.status == 0 {
			cw.status = http.StatusOK
		}
		l.mu.Lock()
		e.Status, e.Bytes = cw.status, cw.bytes
		l.mu.Unlock()
	})
}

// take returns and clears the recorded request lines.
func (l *requestLog) take() []string {
	out := []string{}
	for _, e := range l.takeEntries() {
		out = append(out, e.Line)
	}
	return out
}

// takeEntries returns and clears the recorded requests.
func (l *requestLog) takeEntries() []loggedRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]loggedRequest, len(l.entries))
	for i, e := range l.entries {
		out[i] = *e
	}
	l.entries = nil
	return out
}
