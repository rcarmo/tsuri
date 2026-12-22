package refcorpus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

func prepareWork(path string) error {
	if path == "" {
		return fmt.Errorf("refcorpus: missing work directory")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	existing := abs
	for {
		_, err = os.Lstat(existing)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) {
			return err
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return fmt.Errorf("refcorpus: no work ancestor")
		}
		existing = parent
	}
	canonical, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return err
	}
	if canonical != existing {
		return fmt.Errorf("refcorpus: symlinked work path")
	}
	if entries, err := os.ReadDir(abs); err == nil {
		if len(entries) > 0 {
			return fmt.Errorf("refcorpus: work directory is not empty")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.MkdirAll(abs, 0755)
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type fileEntry struct {
	size   int64
	digest string
}

func inventory(dir string) (map[string]fileEntry, int64, error) {
	files := map[string]fileEntry{}
	var total int64
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir && os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refcorpus: symlink in inventory: %s", path)
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refcorpus: non-regular output: %s", path)
		}
		digest, err := fileDigest(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = fileEntry{info.Size(), digest}
		total += info.Size()
		return nil
	})
	return files, total, err
}
func readBoundedFile(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("refcorpus: invalid bounded file %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("refcorpus: bounded file exceeds limit")
	}
	return data, nil
}

func captureGeneration(out string) (*GenerationEvidence, error) {
	head, err := readBoundedFile(filepath.Join(out, "head.json"), format.MaxHeadSize)
	if err != nil {
		return nil, err
	}
	decoded, err := format.DecodeHead(head)
	if err != nil {
		return nil, err
	}
	manifest, err := readBoundedFile(filepath.Join(out, filepath.FromSlash(decoded.Manifest.Path)), format.MaxManifestStoredSize)
	if err != nil {
		return nil, err
	}
	if _, err = format.DecodeManifest(decoded.Manifest, manifest); err != nil {
		return nil, err
	}
	return &GenerationEvidence{Head: head, Manifest: manifest}, nil
}

func directorySize(dir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refcorpus: symlink in state")
		}
		if d.IsDir() {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("refcorpus: non-regular state file")
		}
		total += st.Size()
		return nil
	})
	return total, err
}

type metricRunner struct {
	binary   string
	prefix   []string
	work     string
	sequence int
}

func (r *metricRunner) run(ctx context.Context, args ...string) (metric CommandMetrics, data []byte, err error) {
	dir := filepath.Join(r.work, "logs")
	if err = os.MkdirAll(dir, 0755); err != nil {
		return
	}
	stem := fmt.Sprintf("%04d-%s", r.sequence, args[0])
	r.sequence++
	metric.Args = append(append([]string(nil), r.prefix...), args...)
	metric.Stdout = filepath.Join("logs", stem+".stdout.json")
	metric.Stderr = filepath.Join("logs", stem+".stderr.log")
	stdout, e := os.OpenFile(filepath.Join(r.work, metric.Stdout), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if e != nil {
		err = e
		return
	}
	stderr, e := os.OpenFile(filepath.Join(r.work, metric.Stderr), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if e != nil {
		stdout.Close()
		err = e
		return
	}
	cmd := exec.CommandContext(ctx, r.binary, metric.Args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	start := time.Now()
	err = cmd.Run()
	metric.WallMS = float64(time.Since(start)) / float64(time.Millisecond)
	if cmd.ProcessState != nil {
		metric.UserMS = float64(cmd.ProcessState.UserTime()) / float64(time.Millisecond)
		metric.SystemMS = float64(cmd.ProcessState.SystemTime()) / float64(time.Millisecond)
		metric.PeakRSSBytes = peakRSS(cmd.ProcessState)
	}
	a, b := stdout.Close(), stderr.Close()
	if err == nil {
		if a != nil {
			err = a
		} else if b != nil {
			err = b
		}
	}
	if err != nil {
		f, e := os.Open(filepath.Join(r.work, metric.Stderr))
		var tail []byte
		if e == nil {
			st, _ := f.Stat()
			if st != nil && st.Size() > 8192 {
				f.Seek(-8192, io.SeekEnd)
			}
			tail, _ = io.ReadAll(io.LimitReader(f, 8192))
			f.Close()
		}
		err = fmt.Errorf("refcorpus: %s: %w: %s", args[0], err, strings.TrimSpace(string(tail)))
		return
	}
	if args[0] == "version" || args[0] == "search" {
		f, e := os.Open(filepath.Join(r.work, metric.Stdout))
		if e != nil {
			err = e
			return
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, 16<<20+1))
		if len(data) > 16<<20 {
			err = fmt.Errorf("refcorpus: CLI response exceeds 16 MiB")
		}
	}
	return
}

func (r *metricRunner) operation(ctx context.Context, name string, prepare []string, state, out string) (op OperationMetrics, err error) {
	op.Name = name
	before, _, err := inventory(out)
	if err != nil {
		return
	}
	first, _, err := r.run(ctx, prepare...)
	op.Commands = append(op.Commands, first)
	if err != nil {
		return
	}
	f, openErr := os.Open(filepath.Join(r.work, first.Stdout))
	if openErr != nil {
		err = openErr
		return
	}
	var plan struct {
		Unchanged bool `json:"unchanged"`
	}
	err = json.NewDecoder(f).Decode(&plan)
	closeErr := f.Close()
	if err != nil {
		return
	}
	if closeErr != nil {
		err = closeErr
		return
	}
	if !plan.Unchanged {
		second, _, publishErr := r.run(ctx, "publish", "--state", state, "--index-dir", out)
		op.Commands = append(op.Commands, second)
		if publishErr != nil {
			err = publishErr
			return
		}
	}
	after, size, err := inventory(out)
	if err != nil {
		return
	}
	op.OutputBytes = size
	op.HeadChanged = before["head.json"] != after["head.json"]
	for p, v := range after {
		if p == "head.json" {
			continue
		}
		if old, ok := before[p]; !ok || old != v {
			op.AddedObjects++
			op.AddedBytes += v.size
		}
	}
	for p, v := range before {
		if p == "head.json" {
			continue
		}
		if next, ok := after[p]; !ok || next != v {
			op.RemovedObjects++
			op.RemovedBytes += v.size
		}
	}
	op.StateBytes, err = directorySize(state)
	return
}

type measuredQuery struct{ name, text, profile, filter string }

func measurementQueries(g *Generator) []measuredQuery {
	en := g.words[0].words
	pt := g.words[1].words
	middle := min(1000, len(en)-1)
	prefix := []rune(en[middle])
	if len(prefix) > 3 {
		prefix = prefix[:3]
	}
	return []measuredQuery{
		{"common-en", en[0], "en", ""}, {"common-pt", pt[0], "pt", ""},
		{"mid", en[middle], "en", ""}, {"rare", en[len(en)-1], "en", ""},
		{"prefix", string(prefix) + "*", "en", ""}, {"phrase", `"` + en[0] + " " + en[1] + `"`, "en", ""},
		{"filter-only", "", "en", "section:notes"},
	}
}
