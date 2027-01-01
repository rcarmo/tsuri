package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rcarmo/tsuri/analysis"
	"github.com/rcarmo/tsuri/format"
	"github.com/rcarmo/tsuri/search"
	"github.com/rcarmo/tsuri/web"
)

// version is the CLI version, set at release time with -ldflags.
var version = "dev"

func runExport(ctx context.Context, args []string, stdout io.Writer) (err error) {
	var dest *once
	out, _, err := outFlag("export", args, 0, 0, func(f *flags) { dest = f.str("dest", "", true) })
	if err != nil {
		return err
	}
	dirs, err := disjoint([2]string{"output", out}, [2]string{"destination", dest.v})
	if err != nil {
		return err
	}
	src, dst := dirs[0], dirs[1]
	if entries, err := os.ReadDir(dst); err == nil && len(entries) > 0 {
		return fail(codeDestNotEmpty, "destination %s is not empty", dest.v)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	limits, err := exportLimits(ctx, fileFetcher(src))
	if err != nil {
		return err
	}
	paths, err := search.Verify(ctx, fileFetcher(src))
	if err != nil {
		return err
	}
	sort.Strings(paths)
	// The export is built in a private directory next to the destination
	// and renamed into place only after it verifies on its own.
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	const exportSyncGroup = 64
	staged := make([]*os.File, 0, exportSyncGroup)
	defer func() {
		for _, f := range staged {
			err = errors.Join(err, f.Close())
		}
	}()
	flush := func() error {
		err := syncExportFiles(staged)
		staged = staged[:0]
		return err
	}
	directories := map[string]struct{}{tmp: {}}
	var total int64
	for _, p := range paths {
		b, err := fileFetcher(src).Fetch(ctx, p, exportReadLimit(p, limits))
		if err != nil {
			return err
		}
		if err := checkDigest(p, b); err != nil {
			return err
		}
		target := filepath.Join(tmp, filepath.FromSlash(p))
		dir := filepath.Dir(target)
		if _, known := directories[dir]; !known {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			for parent := dir; ; parent = filepath.Dir(parent) {
				if _, known := directories[parent]; known {
					break
				}
				directories[parent] = struct{}{}
			}
		}
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		staged = append(staged, f)
		if _, err := f.Write(b); err != nil {
			return err
		}
		if len(staged) == exportSyncGroup {
			if err := flush(); err != nil {
				return err
			}
		}
		total += int64(len(b))
	}
	if len(staged) > 0 {
		if err := flush(); err != nil {
			return err
		}
	}
	again, err := search.Verify(ctx, fileFetcher(tmp))
	if err != nil {
		return fmt.Errorf("verifying the export: %w", err)
	}
	sort.Strings(again)
	if strings.Join(again, "\n") != strings.Join(paths, "\n") {
		return fail(string(format.CodeDigest), "the export's reachable paths differ from the source")
	}
	for _, p := range paths {
		b, err := fileFetcher(tmp).Fetch(ctx, p, exportReadLimit(p, limits))
		if err != nil {
			return err
		}
		if err := checkDigest(p, b); err != nil {
			return err
		}
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	// Sync children before parents, including the temporary root.
	ordered := make([]string, 0, len(directories))
	for dir := range directories {
		ordered = append(ordered, dir)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ordered)))
	for _, dir := range ordered {
		f, err := os.Open(dir)
		if err != nil {
			return err
		}
		if err := errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
	}
	// Remove fails unless the destination is still missing or empty.
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail(codeDestNotEmpty, "destination %s: %v", dest.v, err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	return emit(stdout, map[string]any{"paths": paths, "bytes": total})
}

func syncExportFiles(files []*os.File) error {
	syncErrors := make([]error, len(files))
	var group sync.WaitGroup
	for i, file := range files {
		group.Go(func() { syncErrors[i] = file.Sync() })
	}
	group.Wait()
	var err error
	for i, file := range files {
		if fileErr := errors.Join(syncErrors[i], file.Close()); fileErr != nil {
			err = errors.Join(err, fileErr)
		}
	}
	return err
}

func exportReadLimit(path string, limits map[string]int64) int64 {
	if limit, ok := limits[path]; ok {
		return limit
	}
	return format.MaxStoredSize
}

func exportLimits(ctx context.Context, fetcher search.Fetcher) (map[string]int64, error) {
	raw, err := fetcher.Fetch(ctx, "head.json", format.MaxHeadSize)
	if err != nil {
		return nil, err
	}
	head, err := format.DecodeHead(raw)
	if err != nil {
		return nil, err
	}
	stored, err := fetcher.Fetch(ctx, head.Manifest.Path, int64(head.Manifest.Size))
	if err != nil {
		return nil, err
	}
	manifest, err := format.DecodeManifest(head.Manifest, stored)
	if err != nil {
		return nil, err
	}
	limits := map[string]int64{"head.json": format.MaxHeadSize, head.Manifest.Path: int64(head.Manifest.Size)}
	for _, asset := range manifest.Assets {
		limits[asset.Path] = int64(asset.Size)
	}
	return limits, nil
}

func checkDigest(p string, b []byte) error {
	if p == "head.json" || strings.HasPrefix(p, "client/") {
		return nil
	}
	want, _, _ := strings.Cut(path.Base(p), ".")
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != want {
		return fail(string(format.CodeDigest), "%s does not match its digest", p)
	}
	return nil
}

func runServe(ctx context.Context, args []string, stdout io.Writer) error {
	var addr *once
	out, _, err := outFlag("serve", args, 0, 0, func(f *flags) { addr = f.str("addr", "127.0.0.1:8080", false) })
	if err != nil {
		return err
	}
	if info, err := os.Stat(out); err != nil || !info.IsDir() {
		return fail(codeUsage, "serve: --index-dir %s is not a directory", out)
	}
	ln, err := net.Listen("tcp", addr.v)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: web.Handler(out), ReadHeaderTimeout: 10 * time.Second}
	if err := emit(stdout, map[string]string{"listening": "http://" + ln.Addr().String() + "/"}); err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runVersion(_ context.Context, args []string, stdout io.Writer) error {
	f := newFlags("version")
	if _, err := f.parse(args, 0, 0); err != nil {
		return err
	}
	return emit(stdout, map[string]any{
		"version":  version,
		"format":   map[string]uint32{"major": format.Major, "minor": format.Minor},
		"analyser": analysis.AnalyserVersion,
		"ranking":  format.Ranking,
	})
}
