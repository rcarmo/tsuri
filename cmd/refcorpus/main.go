// Command refcorpus generates and measures the synthetic reference corpus.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"gitea.local/rcarmo/tsuri/internal/refcorpus"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: refcorpus digest|records|site|measure|bench [flags]")
	}
	command := args[0]
	if command == "bench-step" {
		f := flag.NewFlagSet("bench-step", flag.ContinueOnError)
		f.SetOutput(stderr)
		spec := f.String("spec", "", "worker spec JSON")
		stepOut := f.String("out", "", "worker output JSON")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if f.NArg() != 0 || *spec == "" || *stepOut == "" {
			return fmt.Errorf("bench-step requires --spec and --out")
		}
		return refcorpus.RunBenchStep(ctx, *spec, *stepOut)
	}
	switch command {
	case "digest", "records", "site", "measure", "bench":
	default:
		return fmt.Errorf("unknown command %q", command)
	}
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	f.SetOutput(stderr)
	defaultProfile := "r65k"
	if command == "bench" {
		defaultProfile = "r10k"
	}
	profileName := f.String("profile", defaultProfile, "corpus profile (r1k, r5k, r10k, r20k, legacy800)")
	pagesOverride := f.Int("pages", -1, "override page count in the corpus prefix")
	seedOverride := f.Int64("seed", -1, "override corpus seed")
	dest := f.String("out", "", "output file, or site directory (records default: stdout)")
	binary := f.String("tsuri", "", "path to the tsuri binary")
	work := f.String("work", "", "empty scoped working directory")
	report := f.String("report", "", "metrics JSON output path")
	defaultOps := "body:1,body:10,body:100,meta:1,tag:1,add:1,remove:1,noop:1"
	if command == "bench" {
		defaultOps = "noop:1,typo:1,insert3:1,add:1,remove:1,body:10"
	}
	ops := f.String("ops", defaultOps, "ordered kind:count batches")
	trace := f.Bool("trace", false, "request search object traces (the binary must implement --trace)")
	metadata := f.String("metadata", "", "selected searchable metadata fields")
	chunkKiB := f.Int("chunk-kib", 64, "chunk target KiB for bench (64 or 16)")
	cgroupTool := f.String("cgroup-tool", "", "cgroup wrapper script for bench")
	profileTop := f.Bool("pprof", true, "capture and summarise top CPU/alloc symbols in bench")
	stepTimeout := f.Duration("step-timeout", 0, "per-step timeout for bench (0 uses defaults)")
	_ = time.Second
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fmt.Errorf("unexpected arguments")
	}
	var flagErr error
	f.Visit(func(v *flag.Flag) {
		if v.Name == "pages" || v.Name == "seed" || v.Name == "profile" {
			return
		}
		if v.Name == "out" && (command == "records" || command == "site") {
			return
		}
		if command == "measure" && (v.Name == "tsuri" || v.Name == "work" || v.Name == "report" || v.Name == "ops" || v.Name == "trace" || v.Name == "metadata") {
			return
		}
		if command == "bench" && (v.Name == "work" || v.Name == "report" || v.Name == "ops" || v.Name == "chunk-kib" || v.Name == "cgroup-tool" || v.Name == "pprof" || v.Name == "step-timeout") {
			return
		}
		flagErr = fmt.Errorf("--%s is not valid for %s", v.Name, command)
	})
	if flagErr != nil {
		return flagErr
	}
	p, err := refcorpus.ProfileByName(*profileName)
	if err != nil {
		return err
	}
	f.Visit(func(v *flag.Flag) {
		if v.Name == "pages" {
			p.Pages = *pagesOverride
		}
		if v.Name == "seed" {
			if *seedOverride < 0 {
				flagErr = fmt.Errorf("negative seed")
			} else {
				p.Seed = uint64(*seedOverride)
			}
		}
	})
	if flagErr != nil {
		return flagErr
	}
	if _, err := refcorpus.New(p); err != nil {
		return err
	}
	switch command {
	case "digest":
		s, err := refcorpus.Digest(ctx, p)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, s)
		return err
	case "records":
		if *dest == "" {
			return refcorpus.WriteRecords(ctx, out, p)
		}
		file, err := os.OpenFile(*dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		err = refcorpus.WriteRecords(ctx, file, p)
		closeErr := file.Close()
		if err != nil {
			return err
		}
		return closeErr
	case "site":
		if *dest == "" {
			return fmt.Errorf("site requires --out DIR")
		}
		return refcorpus.WriteSite(ctx, *dest, p)
	case "measure":
		if *binary == "" || *work == "" || *report == "" {
			return fmt.Errorf("measure requires --tsuri, --work and --report")
		}
		if err := checkScopedWorkAndReport(*work, *report); err != nil {
			return err
		}
		batches, err := refcorpus.ParseBatches(*ops)
		if err != nil {
			return err
		}
		r, measureErr := refcorpus.Measure(ctx, refcorpus.MeasureOptions{Binary: *binary, Work: *work, Profile: p, Batches: batches, Trace: *trace, Metadata: *metadata})
		if err := refcorpus.WriteReport(*report, r); err != nil {
			return err
		}
		if measureErr != nil {
			return measureErr
		}
		return json.NewEncoder(out).Encode(map[string]string{"report": *report, "status": r.Status})
	case "bench":
		if *work == "" || *report == "" {
			return fmt.Errorf("bench requires --work and --report")
		}
		if err := checkScopedWorkAndReport(*work, *report); err != nil {
			return err
		}
		batches, err := refcorpus.ParseBatches(*ops)
		if err != nil {
			return err
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		r, benchErr := refcorpus.Bench(ctx, refcorpus.BenchOptions{
			SelfBinary:  exe,
			CgroupTool:  *cgroupTool,
			Work:        *work,
			Profile:     p,
			ChunkKiB:    *chunkKiB,
			Batches:     batches,
			ProfileTop:  *profileTop,
			StepTimeout: *stepTimeout,
		})
		b, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(*report), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(*report, append(b, '\n'), 0o644); err != nil {
			return err
		}
		if benchErr != nil {
			return benchErr
		}
		return json.NewEncoder(out).Encode(map[string]any{"report": *report, "steps": len(r.Steps)})
	}
	return nil
}

func checkScopedWorkAndReport(work, report string) error {
	root := os.Getenv("TSURI_TMP_ROOT")
	if root == "" {
		return fmt.Errorf("TSURI_TMP_ROOT is required; use make refcorpus-measure or make bench-build")
	}
	var err error
	root, err = filepath.Abs(root)
	if err != nil {
		return err
	}
	for _, name := range []string{work, report} {
		if err = validateScopedPath(root, name); err != nil {
			return err
		}
	}
	absWork, _ := filepath.Abs(work)
	absReport, _ := filepath.Abs(report)
	rel, _ := filepath.Rel(absWork, absReport)
	if rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..") {
		return fmt.Errorf("report must be outside the working directory")
	}
	if filepath.Ext(absReport) != ".json" {
		return fmt.Errorf("report must have a .json extension")
	}
	return nil
}

func validateScopedPath(root, name string) error {
	abs, err := filepath.Abs(name)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("measurement paths must be inside TSURI_TMP_ROOT")
	}
	ancestor := abs
	for {
		_, err = os.Lstat(ancestor)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) {
			return err
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return fmt.Errorf("no existing output ancestor")
		}
		ancestor = parent
	}
	canonical, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return err
	}
	if canonical != ancestor {
		return fmt.Errorf("symlinked measurement path")
	}
	return nil
}
