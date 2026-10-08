//go:build bdd

package bdd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
)

func TestFieldDemoBrowser(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	host := &publish.LocalHost{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var changes []build.Change
	for _, lang := range []string{"en", "pt"} {
		for i := 0; i < 6; i++ {
			key := lang + string(rune('a'+i))
			body, title, meta := "river fishing", "Heron", "lagoon"
			if lang == "pt" {
				body, title, meta = "rio pesca", "Garça", "lagoa"
			}
			ex, e := analysis.ExtractHTML(key, []byte("<html lang="+lang+"><body>"+body+"</body></html>"))
			if e != nil {
				t.Fatal(e)
			}
			ex.Fields = &analysis.Fields{Meta: map[string]string{"description": meta}, Filters: map[string][]string{"tag": {"water"}}, Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: string(rune('1' + i))}}}
			changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key + ".html", Title: title, Extraction: ex}})
		}
	}
	assets, err := client.Files()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := build.PrepareRecordGeneration(ctx, store, parent, changes, []string{"description"}, index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}, "field-demo", nil, build.WithClient(assets))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = publish.PublishRecords(ctx, store, plan, host); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"preview.html": base64.StdEncoding.EncodeToString(client.PreviewPage())}
	err = filepath.WalkDir(host.Dir, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(host.Dir, path)
		if e != nil {
			return e
		}
		files[filepath.ToSlash(rel)] = base64.StdEncoding.EncodeToString(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range assets {
		files[filepath.Base(file.Name)] = base64.StdEncoding.EncodeToString(file.Data)
	}
	b, err := json.Marshal(map[string]any{"head": "head.json", "files": files})
	if err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(t.TempDir(), "field-demo.json")
	if err = os.WriteFile(fixture, b, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bun", "../../tools/field-demo-check.ts", fixture)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("A-SC058-001 %v\n%s", err, out)
	}
	t.Log(string(out))
}
