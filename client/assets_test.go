package client

import (
	"fmt"
	"testing"
)

func TestDistributionIdentity(t *testing.T) {
	digests := map[string]string{}
	for i, name := range []string{"core.wasm", "tsuri.js", "wasm_exec.js", "worker.js"} {
		digests[name] = fmt.Sprintf("%064d", i)
	}
	// Independently checked with printf of the four name/digest lines | sha256sum.
	if got := BuildID(digests); got != "2b7f6cd1766d40ec" {
		t.Fatalf("build ID %s", got)
	}
	for _, name := range Names {
		if !IsPath("client/2b7f6cd1766d40ec/" + name) {
			t.Fatal("asset path rejected", name)
		}
	}
	for _, path := range []string{"client/2B7F6CD1766D40EC/tsuri.js", "client/2b7f6cd1766d40ec/not-published.js", "client/2b7f6cd1766d40ec/tsuri.js?query", "client/2b7f6cd1766d40ec/tsuri.js#fragment", "client/2b7f6cd1766d40ec/../tsuri.js", "client/2b7f6cd1766d40ec/tsuri.js/", "client/short/tsuri.js"} {
		if IsPath(path) {
			t.Fatalf("invalid asset path accepted: %s", path)
		}
	}
}
