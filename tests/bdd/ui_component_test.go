//go:build bdd

package bdd

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/rcarmo/tsuri/build"
	"github.com/rcarmo/tsuri/client"
)

func TestTsuriSearchWebComponent(t *testing.T) {
	tmp := t.TempDir()
	files, err := client.Files()
	if err != nil {
		t.Fatal(err)
	}
	docs := []struct {
		key, url, lang, cat, body string
	}{
		{"a", "/perf.html", "en", "guide", `<html lang="en"><head><title>Performance Guide</title></head><body><main data-tsuri-body><h1>Performance Guide</h1><h2 id="latency">Browser Latency</h2><p>Fast search performance and <script>window.__xss=1</script> safe highlights.</p></main><div hidden><span data-tsuri-filter="category:guide"></span></div></body></html>`},
		{"b", "/arch.html", "en", "spec", `<html lang="en"><head><title>Architecture Spec</title></head><body><main data-tsuri-body><h1>Architecture Spec</h1><p>Performance budgets and B-tree chunks.</p></main><div hidden><span data-tsuri-filter="category:spec"></span></div></body></html>`},
		{"c", "/pt.html", "pt", "guide", `<html lang="pt"><head><title>Guia em Português</title></head><body><main data-tsuri-body><h1>Guia em Português</h1><p>Garça e café na pesquisa estática.</p></main><div hidden><span data-tsuri-filter="category:guide"></span></div></body></html>`},
	}
	var changes []build.Change
	for _, d := range docs {
		ch, _, err := htmlChange(d.key, d.url, []byte(d.body))
		if err != nil {
			t.Fatal(err)
		}
		changes = append(changes, ch)
	}
	uiHTML := fmt.Sprintf(`<!doctype html><html lang="en"><head><meta charset="utf-8"></head><body>
<tsuri-search id="inline" head="/head.json" prefix="/client/" input-id="q" results-id="results" facets debounce="20"></tsuri-search>
<tsuri-search id="modal" head="/head.json" prefix="/client/" modal shortcut="k" debounce="20"></tsuri-search>
<script>%s</script><script>%s</script></body></html>`, client.Bootstrap(), client.UI())

	site, err := publishClientSiteFiles(tmp, "ui-test", build.Options{}, changes, files, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/ui.html" {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Write([]byte(uiHTML))
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer site.close()

	script := filepath.Join(tmp, "check-ui.ts")
	checkTS := fmt.Sprintf(`
import { chromium, firefox, webkit } from "playwright";
const url = %q;
for (const [name, type] of Object.entries({ chromium, firefox, webkit })) {
  const b = await type.launch({ headless: true });
  try {
    const page = await b.newPage();
    await page.goto(url);
    await page.waitForFunction(() => ! (document.getElementById("q") as HTMLInputElement)?.disabled, null, { timeout: 10000 });

    // 1. Typeahead partial word "perfor" matches both English docs!
    await page.fill("#q", "perfor");
    await page.waitForFunction(() => document.getElementById("results")?.dataset.state === "done" && document.querySelectorAll("#results > li").length === 2, null, { timeout: 10000 });

    // 2. Keyboard navigation: ArrowDown -> first item active, ArrowDown -> second item active, ArrowUp -> first item active!
    await page.focus("#q");
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("ArrowDown");
    const activeIdx2 = await page.evaluate(() => Array.from(document.querySelectorAll("#results > li")).findIndex(el => el.classList.contains("tsuri-ui-active")));
    if (activeIdx2 !== 1) throw new Error(name + ": ArrowDown expected active 1, got " + activeIdx2);
    await page.keyboard.press("ArrowUp");
    const activeIdx1 = await page.evaluate(() => Array.from(document.querySelectorAll("#results > li")).findIndex(el => el.classList.contains("tsuri-ui-active")));
    if (activeIdx1 !== 0) throw new Error(name + ": ArrowUp expected active 0, got " + activeIdx1);

    // 3. Facet filtering: click "spec (1)" chip -> narrows to 1 result!
    const specChip = page.locator("#inline .tsuri-ui-chip", { hasText: "spec (1)" });
    await specChip.click();
    await page.waitForFunction(() => document.getElementById("results")?.dataset.state === "done" && document.querySelectorAll("#results > li").length === 1, null, { timeout: 5000 });

    // 4. Escape clears query and resets to idle!
    await page.focus("#q");
    await page.keyboard.press("Escape");
    await page.waitForFunction(() => document.getElementById("results")?.dataset.state === "idle", null, { timeout: 5000 });

    // 5. Multi-profile Portuguese accent-folded query ("garca") works out of the box!
    await page.fill("#q", "garca");
    await page.waitForFunction(() => document.getElementById("results")?.dataset.state === "done" && document.querySelectorAll("#results > li").length === 1, null, { timeout: 5000 });

    // 6. Modal mode opens on Ctrl+K and closes on Escape!
    await page.keyboard.press("Control+k");
    await page.waitForFunction(() => (document.querySelector("#modal dialog") as HTMLDialogElement)?.open === true, null, { timeout: 5000 });
    await page.keyboard.press("Escape");
    await page.waitForFunction(() => (document.querySelector("#modal dialog") as HTMLDialogElement)?.open === false, null, { timeout: 5000 });

    // 7. XSS probe never executed!
    const xss = await page.evaluate(() => (window as any).__xss);
    if (xss !== undefined) throw new Error(name + ": XSS executed");
    console.log(JSON.stringify({ engine: name, ok: true }));
  } finally {
    await b.close();
  }
}
`, site.srv.URL+"/ui.html")
	if err := os.WriteFile(script, []byte(checkTS), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bun", script)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("multi-engine <tsuri-search> failed: %v\n%s", err, out)
	}
}
