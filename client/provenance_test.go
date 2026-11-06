package client

import (
	"encoding/json"
	"testing"
)

func TestProvenanceToolchains(t *testing.T) {
	valid := func() Provenance {
		return Provenance{Schema: ProvenanceSchema, Runtime: "tinygo-wasip1-jspi", Go: "go1.27.1", GoExperiment: "nojsonv2", TinyGo: "0.44.0", LLVM: "22.1.4", Binaryen: "wasm-opt version 131 (version_131)", Command: []string{"tinygo", "build"}, OptimiseCommand: []string{"wasm-opt", "-Oz", "--converge"}}
	}
	cases := []struct {
		name   string
		change func(*Provenance)
	}{
		{"valid", func(*Provenance) {}},
		{"other runtime", func(p *Provenance) { p.Runtime = "go-wasip1-jspi" }},
		{"schema", func(p *Provenance) { p.Schema = "tsuri-client-provenance-v2" }},
		{"tinygo", func(p *Provenance) { p.TinyGo = "0.42.0" }},
		{"go", func(p *Provenance) { p.Go = "go1.26.0" }},
		{"go experiment", func(p *Provenance) { p.GoExperiment = "jsonv2" }},
		{"missing experiment", func(p *Provenance) { p.GoExperiment = "" }},
		{"llvm", func(p *Provenance) { p.LLVM = "21.1.0" }},
		{"binaryen", func(p *Provenance) { p.Binaryen = "wasm-opt version 130 (version_130)" }},
		{"compiler command", func(p *Provenance) { p.Command = nil }},
		{"optimiser command", func(p *Provenance) { p.OptimiseCommand = nil }},
		{"empty argument", func(p *Provenance) { p.OptimiseCommand = []string{""} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := valid()
			c.change(&p)
			raw, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			_, err = decodeProvenance(raw)
			if (err == nil) != (c.name == "valid") {
				t.Fatalf("provenance verdict: %v", err)
			}
		})
	}
	raw, err := json.Marshal(valid())
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{append(append([]byte{}, raw...), []byte("\n{}")...), append(append([]byte{}, raw[:len(raw)-1]...), []byte(`,"unknown":true}`)...)} {
		if _, err := decodeProvenance(data); err == nil {
			t.Fatal("invalid provenance accepted")
		}
	}
}
