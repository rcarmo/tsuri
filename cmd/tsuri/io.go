package main

import (
	"context"
	"fmt"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"io"
	"io/fs"
	"os"
	"strings"
)

func outFlag(name string, args []string, min, max int, configure func(*flags)) (string, []string, error) {
	f := newFlags(name)
	out := f.str("out", "", true)
	if configure != nil {
		configure(f)
	}
	rest, err := f.parse(args, min, max)
	if err != nil {
		return "", nil, err
	}
	if out.v == "" {
		return "", nil, fail(codeUsage, "--out must not be empty")
	}
	root, err := resolve(out.v)
	return root, rest, err
}

type fileFetcher string

func (fetcher fileFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit < 0 || path == "." || !fs.ValidPath(path) || strings.Contains(path, "\\") {
		return nil, fmt.Errorf("invalid bounded public read: %s", path)
	}
	root, err := os.OpenRoot(string(fetcher))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	prefix := ""
	for _, segment := range strings.Split(path, "/") {
		if prefix != "" {
			prefix += "/"
		}
		prefix += segment
		info, err := root.Lstat(prefix)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fail(codeUnsafePath, "symbolic public path: %s", path)
		}
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fail(codeUnsafePath, "not a regular file: %s", path)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, &format.Error{Code: format.CodeSize, Message: fmt.Sprintf("file exceeds its byte limit: %s", path)}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}
