package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rcarmo/tsuri/state"
)

// cli runs a command in-process and returns its output and error code.
func cli(t *testing.T, args ...string) (map[string]any, string) {
	t.Helper()
	var out bytes.Buffer
	err := dispatch(context.Background(), args, &out)
	if err != nil {
		return nil, codeOf(err)
	}
	var v map[string]any
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		t.Fatalf("%v: output %q: %v", args, out.String(), err)
	}
	return v, ""
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, body := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func page(lang, body string) string {
	return `<!doctype html><html lang="` + lang + `"><body>` + body + `</body></html>`
}

func TestUsageErrors(t *testing.T) {
	dir := t.TempDir()
	st, site, out := filepath.Join(dir, "state"), filepath.Join(dir, "site"), filepath.Join(dir, "out")
	for name, args := range map[string][]string{
		"no command":         {},
		"unknown command":    {"index"},
		"unknown flag":       {"check", "--index-dir", dir, "--verbose"},
		"missing flag":       {"check"},
		"repeated flag":      {"check", "--index-dir", dir, "--index-dir", dir},
		"positional":         {"check", "--index-dir", dir, "extra"},
		"no query":           {"search", "--index-dir", dir},
		"two queries":        {"search", "--index-dir", dir, "a", "b"},
		"flag after query":   {"search", "--index-dir", dir, "a", "--limit", "3"},
		"bad limit":          {"search", "--index-dir", dir, "--limit", "0", "a"},
		"bad filter":         {"search", "--index-dir", dir, "--filter", "colour", "a"},
		"bad sort":           {"search", "--index-dir", dir, "--sort", "date:up", "a"},
		"no input":           {"prepare", "--state", st},
		"both inputs":        {"prepare", "--state", st, "--index-dir", out, "--site", site, "--records", "r.jsonl"},
		"empty output":       {"prepare", "--state", st, "--index-dir", "", "--site", site},
		"bad keep":           {"gc", "--state", st, "--index-dir", dir + "/o", "--keep", "0"},
		"version positional": {"version", "x"},
		"repeated bool":      {"publish", "--state", st, "--index-dir", dir + "/o", "--dry-run", "--dry-run=false"},
		"bad bool":           {"publish", "--state", st, "--index-dir", dir + "/o", "--dry-run=maybe"},
	} {
		if _, code := cli(t, args...); code != codeUsage {
			t.Errorf("%s: code %q", name, code)
		}
	}
}

func TestOverlappingDirectories(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"site/a.html": page("en", "heron")})
	site := filepath.Join(dir, "site")
	if err := os.Symlink(site, filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	// A link whose target does not exist yet would place state in the site.
	if err := os.Symlink(filepath.Join(site, "private"), filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"state in site":       {"prepare", "--state", filepath.Join(site, "state"), "--index-dir", filepath.Join(dir, "out"), "--site", site},
		"site in state":       {"prepare", "--state", dir, "--index-dir", filepath.Join(dir, "out"), "--site", site},
		"state through alias": {"prepare", "--state", filepath.Join(dir, "alias", "st"), "--index-dir", filepath.Join(dir, "out"), "--site", site},
		"output is state":     {"publish", "--state", filepath.Join(dir, "x"), "--index-dir", filepath.Join(dir, "x")},
		"output in state":     {"publish", "--state", filepath.Join(dir, "x"), "--index-dir", filepath.Join(dir, "x", "out")},
		"export into source":  {"export", "--index-dir", site, "--dest", filepath.Join(site, "export")},
		"dangling link":       {"prepare", "--state", filepath.Join(dir, "dangling"), "--index-dir", filepath.Join(dir, "out"), "--site", site},
	} {
		if _, code := cli(t, args...); code != codeUnsafePath {
			t.Errorf("%s: code %q", name, code)
		}
	}
}

func TestScanMapsPagesAndSkipsHidden(t *testing.T) {
	dir := t.TempDir()
	site := filepath.Join(dir, "site")
	writeFiles(t, site, map[string]string{
		"index.html":  page("en", `<h1 id="t">Home page</h1><p>heron</p>`),
		"a/index.htm": page("en", `<p>gull</p>`),
		"a/titled.html": `<html lang="en"><head><title> Grey
  heron </title></head><body><h1 id="h">Heading</h1><p>heron</p><svg><title>Not this</title></svg></body></html>`,
		"a/b.html":          `<!doctype html><html lang="en"><head><meta data-tsuri-meta="title:Meta title"></head><body><h1 id="x">Heading</h1><p>tern</p></body></html>`,
		"notes.txt":         "heron",
		".drafts/hid.html":  page("en", "heron"),
		"a/.secret.html":    page("en", "heron"),
		"a/upper.HTML":      page("en", "kestrel"),
		"deep/er/page.html": page("pt", "garça"),
	})
	changes, seen, err := scanSite(site)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]string{}
	for _, c := range changes {
		got[c.Upsert.SourceKey] = [2]string{c.Upsert.URL, c.Upsert.Title}
	}
	want := map[string][2]string{
		"index.html":        {"/", "Home page"},
		"a/index.htm":       {"/a/", "/a/"},
		"a/titled.html":     {"/a/titled.html", "Grey heron"},
		"a/b.html":          {"/a/b.html", "Meta title"},
		"a/upper.HTML":      {"/a/upper.HTML", "/a/upper.HTML"},
		"deep/er/page.html": {"/deep/er/page.html", "/deep/er/page.html"},
	}
	if len(got) != len(want) || len(seen) != len(want) {
		t.Fatalf("scanned %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %v, want %v", k, got[k], v)
		}
	}
}

func TestScanRejectsLinksAndUnreadableInput(t *testing.T) {
	dir := t.TempDir()
	site := filepath.Join(dir, "site")
	writeFiles(t, site, map[string]string{"a.html": page("en", "heron"), "../outside.html": page("en", "secret")})
	link := filepath.Join(site, "b.html")
	if err := os.Symlink(filepath.Join(dir, "outside.html"), link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := scanSite(site); codeOf(err) != codeUnsafePath {
		t.Fatalf("a linked page gave %v", err)
	}
	os.Remove(link)
	if _, _, err := scanSite(filepath.Join(dir, "missing")); codeOf(err) != codeIncompleteInput {
		t.Fatalf("a missing root gave %v", err)
	}
	if err := os.WriteFile(filepath.Join(site, "big.html"), bytes.Repeat([]byte("a"), maxPage+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := scanSite(site); codeOf(err) != codeIncompleteInput {
		t.Fatalf("an oversized page gave %v", err)
	}
	os.Remove(filepath.Join(site, "big.html"))
	if os.Geteuid() != 0 {
		if err := os.Chmod(filepath.Join(site, "a.html"), 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(filepath.Join(site, "a.html"), 0o644)
		if _, _, err := scanSite(site); codeOf(err) != codeIncompleteInput {
			t.Fatalf("an unreadable page gave %v", err)
		}
	}
}

func TestRecords(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) string {
		p := filepath.Join(dir, "r.jsonl")
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := `{"upsert":{"key":"a","url":"/a/","title":"A","html":"<p>heron</p>"}}

{"remove":"b"}
`
	changes, err := readRecords(write(good))
	if err != nil || len(changes) != 2 || changes[0].Upsert.Title != "A" || changes[1].Remove != "b" {
		t.Fatalf("records %+v, %v", changes, err)
	}
	for name, s := range map[string]string{
		"unknown field":       `{"upsert":{"key":"a","url":"/a","html":"","colour":1}}`,
		"duplicate action":    `{"remove":"a","remove":"b"}`,
		"duplicate input key": `{"upsert":{"key":"a","key":"b","url":"/a","html":""}}`,
		"null extra action":   `{"upsert":null,"remove":"a"}`,
		"invalid UTF-8":       "{\"remove\":\"bad\xff\"}",
		"both":                `{"upsert":{"key":"a","url":"/a","html":""},"remove":"b"}`,
		"neither":             `{}`,
		"null":                `null`,
		"no key":              `{"upsert":{"url":"/a","html":""}}`,
		"no url":              `{"upsert":{"key":"a","html":""}}`,
		"empty remove":        `{"remove":""}`,
		"trailing":            `{"remove":"a"} {"remove":"b"}`,
		"extra brace":         `{"remove":"a"}}`,
		"extra bracket":       `{"remove":"a"}]`,
		"not json":            `remove a`,
	} {
		_, err := readRecords(write(good + s + "\n"))
		if codeOf(err) != codeInvalidRecords || !strings.Contains(err.Error(), "line 4") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPrepareStagesAndCompleteRemoves(t *testing.T) {
	dir := t.TempDir()
	site, st, out := filepath.Join(dir, "site"), filepath.Join(dir, "state"), filepath.Join(dir, "out")
	writeFiles(t, site, map[string]string{"a.html": page("en", "heron"), "b.html": page("en", "gull")})
	if _, code := cli(t, "publish", "--state", st, "--index-dir", out); code != codeNothingStaged {
		t.Fatalf("publish before prepare: %q", code)
	}
	if _, code := cli(t, "prepare", "--state", st, "--index-dir", out, "--site", site); code != "" {
		t.Fatal(code)
	}
	res, code := cli(t, "publish", "--state", st, "--index-dir", out, "--dry-run")
	if code != "" || res["dry_run"] != true {
		t.Fatalf("dry run %v %q", res, code)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("the dry run created the output: %v", err)
	}
	if res, code = cli(t, "publish", "--state", st, "--index-dir", out); code != "" || res["receipt"] == nil {
		t.Fatalf("publish %v %q", res, code)
	}
	if _, err := os.Stat(filepath.Join(st, "plan.json")); !os.IsNotExist(err) {
		t.Fatal("the staged plan survived publication")
	}
	// An unchanged scan stages nothing.
	if res, code = cli(t, "prepare", "--state", st, "--index-dir", out, "--site", site); code != "" || res["unchanged"] != true {
		t.Fatalf("unchanged prepare %v %q", res, code)
	}
	// Without --complete a missing page stays live; with it, it goes.
	os.Remove(filepath.Join(site, "b.html"))
	if res, _ = cli(t, "prepare", "--state", st, "--index-dir", out, "--site", site); res["unchanged"] != true {
		t.Fatalf("an incomplete scan changed the index: %v", res)
	}
	if res, _ = cli(t, "prepare", "--state", st, "--index-dir", out, "--site", site, "--complete"); res["unchanged"] != false {
		t.Fatalf("a complete scan did not remove b: %v", res)
	}
	if _, code = cli(t, "publish", "--state", st, "--index-dir", out); code != "" {
		t.Fatal(code)
	}
	res, _ = cli(t, "search", "--index-dir", out, "gull")
	if res["total"] != float64(0) {
		t.Fatalf("gull still matches: %v", res)
	}
	store, err := state.Open(st, out)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := store.Root(context.Background())
	if err != nil || pub == nil || pub.Pointer.Revision != 2 {
		t.Fatalf("published pointer: %v %v", pub, err)
	}
	// A stale staged plan is rejected rather than published over a newer
	// generation.
	writeFiles(t, site, map[string]string{"c.html": page("en", "tern")})
	if _, code = cli(t, "prepare", "--state", st, "--index-dir", out, "--site", site); code != "" {
		t.Fatal(code)
	}
	stale, err := os.ReadFile(filepath.Join(st, "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, code = cli(t, "publish", "--state", st, "--index-dir", out); code != "" {
		t.Fatal(code)
	}
	writeFiles(t, st, map[string]string{"plan.json": string(stale)})
	if _, code = cli(t, "publish", "--state", st, "--index-dir", out); code == "" {
		t.Fatal("a stale staged plan was published")
	}
}

// A-SC014-003: the CLI resolves selected compact references before rendering.
func TestSearchResolvesCompactResults(t *testing.T) {
	dir := t.TempDir()
	site, st, out := filepath.Join(dir, "site"), filepath.Join(dir, "state"), filepath.Join(dir, "out")
	writeFiles(t, site, map[string]string{"a.html": `<html lang="en"><head><title>Grey heron</title></head><body><h2 id="dusk">At dusk</h2><p>heron at dusk</p><h2 id="dawn">At dawn</h2><p>gulls at dawn</p></body></html>`})
	for _, args := range [][]string{
		{"prepare", "--state", st, "--index-dir", out, "--site", site},
		{"publish", "--state", st, "--index-dir", out},
	} {
		if _, code := cli(t, args...); code != "" {
			t.Fatal(code)
		}
	}
	res, code := cli(t, "search", "--index-dir", out, "--limit", "1", "heron")
	if code != "" || res["total"] != float64(1) {
		t.Fatalf("search: %v %q", res, code)
	}
	hits := res["results"].([]any)
	if len(hits) != 1 {
		t.Fatalf("results: %v", hits)
	}
	hit := hits[0].(map[string]any)
	if hit["url"] != "/a.html" || hit["title"] != "Grey heron" || hit["score"].(float64) <= 0 || !strings.Contains(hit["excerpt"].(string), "heron") {
		t.Fatalf("unresolved CLI result: %v", hit)
	}
	sections, ok := hit["sub_results"].([]any)
	if !ok || len(sections) != 1 {
		t.Fatalf("search sub_results: %v", hit["sub_results"])
	}
	section := sections[0].(map[string]any)
	if section["id"] != "dusk" || section["title"] != "At dusk" || section["url"] != "/a.html#dusk" || section["excerpt"] != "At dusk heron at dusk" {
		t.Fatalf("wrong sub-result: %v", section)
	}
	highlights := section["highlights"].([]any)
	if len(highlights) != 1 || highlights[0].(map[string]any)["start"] != float64(8) || highlights[0].(map[string]any)["end"] != float64(13) {
		t.Fatalf("wrong sub-result highlights: %v", highlights)
	}

}

func TestExportAndCheck(t *testing.T) {
	dir := t.TempDir()
	site, st, out, dest := filepath.Join(dir, "site"), filepath.Join(dir, "state"), filepath.Join(dir, "out"), filepath.Join(dir, "dest")
	writeFiles(t, site, map[string]string{"a.html": page("en", "heron"), "b.html": page("pt", "garça")})
	cli(t, "prepare", "--state", st, "--index-dir", out, "--site", site)
	if _, code := cli(t, "publish", "--state", st, "--index-dir", out); code != "" {
		t.Fatal(code)
	}
	check, code := cli(t, "check", "--index-dir", out)
	if code != "" {
		t.Fatal(code)
	}
	exp, code := cli(t, "export", "--index-dir", out, "--dest", dest)
	if code != "" {
		t.Fatal(code)
	}
	if !slices.Equal(toStrings(check["paths"]), toStrings(exp["paths"])) {
		t.Fatalf("check %v, export %v", check["paths"], exp["paths"])
	}
	if _, code = cli(t, "export", "--index-dir", out, "--dest", dest); code != codeDestNotEmpty {
		t.Fatalf("export into a non-empty destination: %q", code)
	}
	// An existing empty destination is accepted; no temporary directory
	// remains.
	empty := filepath.Join(dir, "empty")
	os.Mkdir(empty, 0o755)
	if _, code = cli(t, "export", "--index-dir", out, "--dest", empty); code != "" {
		t.Fatalf("export into an empty destination: %q", code)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 5 {
		t.Fatalf("export left %d entries in %s", len(entries), dir)
	}
	// A corrupted object fails the export.
	for _, p := range toStrings(check["paths"]) {
		if strings.HasPrefix(p, "objects/") {
			writeFiles(t, out, map[string]string{p: "corrupt"})
			break
		}
	}
	if _, code = cli(t, "export", "--index-dir", out, "--dest", filepath.Join(dir, "dest2")); code == "" {
		t.Fatal("a corrupt output was exported")
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestGCCommandAndDeepCheck(t *testing.T) {
	dir := t.TempDir()
	site, st, out := filepath.Join(dir, "site"), filepath.Join(dir, "state"), filepath.Join(dir, "out")
	writeFiles(t, site, map[string]string{"a.html": page("en", "heron")})
	cli(t, "prepare", "--state", st, "--index-dir", out, "--site", site, "--complete")
	cli(t, "publish", "--state", st, "--index-dir", out)
	deep, code := cli(t, "check", "--index-dir", out, "--deep", "--state", st)
	if code != "" || deep["deep"] != true {
		t.Fatalf("check --deep without source: %v %q", deep, code)
	}
	deepSrc, code := cli(t, "check", "--index-dir", out, "--deep", "--state", st, "--site", site)
	if code != "" || deepSrc["deep"] != true {
		t.Fatalf("check --deep with source: %v %q", deepSrc, code)
	}
	res, code := cli(t, "gc", "--state", st, "--index-dir", out, "--keep", "2")
	if code != "" || res["applied"] != false {
		t.Fatalf("gc %v %q", res, code)
	}
	if _, code = cli(t, "gc", "--state", st, "--index-dir", out, "--keep", "0"); code != codeUsage {
		t.Fatalf("invalid keep: %q", code)
	}
	if _, code = cli(t, "gc", "--state", st, "--index-dir", out, "--retain", "manifests/x.json"); code != codeUsage {
		t.Fatalf("unknown retained manifest: %q", code)
	}
}

func TestVersion(t *testing.T) {
	res, code := cli(t, "version")
	if code != "" || res["analyser"] == "" || res["ranking"] == "" || res["format"] == nil {
		t.Fatalf("version %v %q", res, code)
	}
}

func layoutSuccess(t *testing.T, args ...string) map[string]any {
	t.Helper()
	res, code := cli(t, args...)
	if code != "" {
		t.Fatalf("%v failed with code %q", args, code)
	}
	return res
}

func layoutDirs(t testing.TB) (site, private, out string) {
	t.Helper()
	base := t.TempDir()
	return filepath.Join(base, "site"), filepath.Join(base, "private"), filepath.Join(base, "public")
}

func layoutHTML(title, body string) string {
	return `<html lang="en"><head><title>` + title + `</title></head><body>` + body + `</body></html>`
}
