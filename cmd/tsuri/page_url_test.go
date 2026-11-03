package main

import (
	"net/url"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestPageURLPathRoundTrip(t *testing.T) {
	for _, tc := range []struct{ key, path string }{
		{"a#b.html", "/a#b.html"}, {"a?b.html", "/a?b.html"},
		{"a%20b.html", "/a%20b.html"}, {"a b.html", "/a b.html"},
		{"a#b/index.html", "/a#b/"}, {"café/ação.htm", "/café/ação.htm"},
		{"a+b;=.html", "/a+b;=.html"}, {"index.html", "/"},
		{"a/index.htm", "/a/"}, {"a.html", "/a.html"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			got := pageURL(tc.key)
			u, err := url.Parse(got)
			if err != nil || u.Path != tc.path || u.RawQuery != "" || u.Fragment != "" {
				t.Fatalf("filename changed meaning: %q -> %q (%v)", tc.key, got, err)
			}
			if err := format.CheckRecord(&format.Fragment{DocID: 1, URL: got}); err != nil {
				t.Fatalf("generated URL rejected: %v", err)
			}
		})
	}
}
