// Command tsuri builds, publishes, checks, exports and serves Tsuri
// static search indexes (TSURI-001). See docs/spec/TSURI-001-cli.md.
//
// Every command prints one JSON object on standard output on success.
// A failure prints {"error":{"code":…,"message":…}} on standard error
// and exits 2 for usage errors and 1 otherwise.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
)

// CLI error codes (TSURI-001.1).
const (
	codeUsage           = "usage"
	codeIncompleteInput = "incomplete_input"
	codeUnsafePath      = "unsafe_path"
	codeInvalidRecords  = "invalid_records"
	codeNothingStaged   = "nothing_staged"
	codeDestNotEmpty    = "dest_not_empty"
	codeFailed          = "failed"
)

// cliError is a failure with a machine-readable code.
type cliError struct {
	code string
	err  error
}

func (e *cliError) Error() string { return e.err.Error() }
func (e *cliError) Unwrap() error { return e.err }

func fail(code string, format string, args ...any) error {
	return &cliError{code: code, err: fmt.Errorf(format, args...)}
}

// codeOf returns err's CLI or package code.
func codeOf(err error) string {
	var ce *cliError
	if errors.As(err, &ce) {
		return ce.code
	}
	for _, f := range []func(error) format.Code{publish.CodeOf, build.CodeOf, format.CodeOf} {
		if c := f(err); c != "" {
			return string(c)
		}
	}
	return codeFailed
}

type command struct {
	usage string
	run   func(ctx context.Context, args []string, stdout io.Writer) error
}

var commands map[string]command

func init() {
	commands = map[string]command{
		"prepare":  {"prepare --state DIR (--site DIR [--complete] | --records FILE) [--lineage NAME] [--fields] [--metadata NAME,NAME]", runPrepare},
		"publish":  {"publish --state DIR --out DIR [--dry-run]", runPublish},
		"recover":  {"recover --state DIR --out DIR", runRecover},
		"rollback": {"rollback --state DIR --out DIR", runRollback},
		"check":    {"check --out DIR", runCheck},
		"search":   {"search --out DIR [--profile P] [--filter F:V]... [--exclude F:V]... [--sort F[:desc]] [--facets] [--limit N] QUERY", runSearch},
		"export":   {"export --out DIR --dest DIR", runExport},
		"gc":       {"gc --state DIR --out DIR --retention D --lifetime D --grace D [--retain MANIFEST]... [--apply]", runGC},
		"serve":    {"serve --out DIR [--addr HOST:PORT]", runServe},
		"record-update": {"record-update --state DIR --out DIR (--site DIR | --records FILE | --recover) [--metadata NAME,NAME]", func(ctx context.Context, args []string, out io.Writer) error {
			receipt, err := runRecordUpdate(ctx, args)
			if err != nil {
				return err
			}
			return emit(out, receipt)
		}},
		"version": {"version", runVersion},
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := dispatch(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil {
		code := codeOf(err)
		b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": err.Error()}})
		fmt.Fprintln(os.Stderr, string(b))
		if code == codeUsage {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func dispatch(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fail(codeUsage, "missing command; commands: %s", names())
	}
	c, ok := commands[args[0]]
	if !ok {
		return fail(codeUsage, "unknown command %q; commands: %s", args[0], names())
	}
	return c.run(ctx, args[1:], stdout)
}

func names() string {
	return "prepare, publish, recover, rollback, check, search, export, gc, serve, record-update, version"
}

// emit prints v as the command's JSON result.
func emit(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// flags is a strict flag set: single-value flags may be given once, and
// positional arguments are counted (TSURI-001.1).
type flags struct {
	fs       *flag.FlagSet
	required []string
}

func newFlags(name string) *flags {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return &flags{fs: fs}
}

// once is a string flag that may be set at most once.
type once struct {
	v   string
	set bool
}

func (o *once) String() string { return o.v }
func (o *once) Set(s string) error {
	if o.set {
		return errors.New("given more than once")
	}
	o.v, o.set = s, true
	return nil
}

// many is a repeatable string flag.
type many []string

func (m *many) String() string     { return strings.Join(*m, ",") }
func (m *many) Set(s string) error { *m = append(*m, s); return nil }

func (f *flags) str(name, def string, required bool) *once {
	o := &once{v: def}
	f.fs.Var(o, name, "")
	if required {
		f.required = append(f.required, name)
	}
	return o
}

func (f *flags) list(name string) *many {
	m := &many{}
	f.fs.Var(m, name, "")
	return m
}

// onceBool is a boolean flag that may be given at most once.
type onceBool struct {
	v   bool
	set bool
}

func (o *onceBool) String() string   { return strconv.FormatBool(o.v) }
func (o *onceBool) IsBoolFlag() bool { return true }
func (o *onceBool) Set(s string) error {
	if o.set {
		return errors.New("given more than once")
	}
	v, err := strconv.ParseBool(s)
	if err != nil {
		return err
	}
	o.v, o.set = v, true
	return nil
}

func (f *flags) boolean(name string) *bool {
	o := &onceBool{}
	f.fs.Var(o, name, "")
	return &o.v
}

// parse parses args and requires between min and max positional
// arguments.
func (f *flags) parse(args []string, min, max int) ([]string, error) {
	if err := f.fs.Parse(args); err != nil {
		return nil, fail(codeUsage, "%s: %v; usage: tsuri %s", f.fs.Name(), err, commands[f.fs.Name()].usage)
	}
	given := map[string]bool{}
	f.fs.Visit(func(fl *flag.Flag) { given[fl.Name] = true })
	for _, r := range f.required {
		if !given[r] {
			return nil, fail(codeUsage, "%s: --%s is required; usage: tsuri %s", f.fs.Name(), r, commands[f.fs.Name()].usage)
		}
	}
	rest := f.fs.Args()
	if len(rest) < min || len(rest) > max {
		return nil, fail(codeUsage, "%s: got %d positional arguments; usage: tsuri %s", f.fs.Name(), len(rest), commands[f.fs.Name()].usage)
	}
	return rest, nil
}

// given reports whether flag name was set on the command line.
func (f *flags) given(name string) bool {
	set := false
	f.fs.Visit(func(fl *flag.Flag) { set = set || fl.Name == name })
	return set
}
