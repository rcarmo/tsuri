package search

import (
	"context"
	"strings"
	"testing"

	"github.com/rcarmo/tsuri/analysis"
	"github.com/rcarmo/tsuri/index"
)

func TestCJKAndEuropeanMultilingualSearch(t *testing.T) {
	ctx := context.Background()
	jaEx, err := analysis.ExtractHTML("ja.html", []byte(`<html lang="ja"><head><title>日本語検索</title></head><body><p>日本語の全文検索エンジンは高速に動作します。</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	zhEx, err := analysis.ExtractHTML("zh.html", []byte(`<html lang="zh-CN"><head><title>中文搜索</title></head><body><p>轻量级静态网站全文搜索引擎，无需后端服务器。</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	deEx, err := analysis.ExtractHTML("de.html", []byte(`<html lang="de"><head><title>Bücher</title></head><body><p>Die schnellen Suchmaschinen finden Bücher sofort.</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	frEx, err := analysis.ExtractHTML("fr.html", []byte(`<html lang="fr"><head><title>Pêcheurs</title></head><body><p>Les pêcheurs naviguent tranquillement.</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	enMixed, err := analysis.ExtractHTML("en.html", []byte(`<html lang="en"><head><title>Tsuri 釣り</title></head><body><p>Tsuri (釣り, "fishing") indexes static sites.</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}

	f := queryFixtureFor(t, []index.Document{
		{ID: 0, URL: "/ja", Extraction: jaEx},
		{ID: 1, URL: "/zh", Extraction: zhEx},
		{ID: 2, URL: "/de", Extraction: deEx},
		{ID: 3, URL: "/fr", Extraction: frEx},
		{ID: 4, URL: "/en", Extraction: enMixed},
	}, nil)

	cases := []struct {
		name     string
		profiles []string
		query    string
		wantDoc  uint32
		wantMark string
	}{
		{"japanese-mid-sentence-kanji", []string{"ja"}, "全文検索", 0, "全文検索"},
		{"japanese-katakana", []string{"ja"}, "エンジン", 0, "エンジン"},
		{"chinese-mid-sentence", []string{"zh"}, "搜索引擎", 1, "搜索引擎"},
		{"chinese-across-comma-false-check", []string{"zh"}, "无需后端", 1, "无需后端"},
		{"mixed-en-cjk", []string{"en", "ja", "zh"}, "Tsuri 釣り", 4, "釣り"},
		{"german-umlaut-folded", []string{"de"}, "bucher", 2, "Bücher"},
		{"french-stem-and-fold", []string{"fr"}, "pecheur", 3, "pêcheurs"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := f.e.Run(ctx, Request{Text: tc.query, Profiles: tc.profiles, Prefix: PrefixAuto, Page: &Page{Limit: 10}})
			if err != nil {
				t.Fatalf("query %q failed: %v", tc.query, err)
			}
			if resp.Total != 1 || resp.Results[0].DocID != tc.wantDoc {
				t.Fatalf("query %q: got total=%d results=%+v, want doc %d", tc.query, resp.Total, resp.Results, tc.wantDoc)
			}
			res, frag, err := f.e.Data(ctx, resp.Results[0].Reference())
			if err != nil {
				t.Fatal(err)
			}
			ex := res.Excerpt(frag, 30)
			var marked strings.Builder
			runes16 := []rune(ex.Text)
			_ = runes16
			for _, h := range ex.Bytes {
				marked.WriteString(ex.Text[h.Start:h.End])
			}
			if !strings.Contains(marked.String(), tc.wantMark) {
				t.Fatalf("query %q excerpt %q marked %q, want substring %q", tc.query, ex.Text, marked.String(), tc.wantMark)
			}
		})
	}

	// Ensure scrambled CJK characters ("索検" instead of "検索") do NOT match!
	resp, err := f.e.Run(ctx, Request{Text: "索検", Profiles: []string{"ja"}, Prefix: PrefixAuto})
	if err != nil || resp.Total != 0 {
		t.Fatalf("scrambled CJK phrase matched unexpectedly: %+v %v", resp, err)
	}
}
