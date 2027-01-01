package index

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rcarmo/tsuri/format"
	"github.com/rcarmo/tsuri/internal/publicfs"
)

func (output *Output) write(ctx context.Context, destination string, fault func(string) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if output == nil || len(output.head) == 0 || len(output.files) == 0 || destination == "" {
		return invalid(format.CodeInvalid, "uninitialised output or empty destination")
	}
	writer, err := publicfs.Open(ctx, destination, fault)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, writer.Close()) }()
	release, err := writer.Lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	var batch []publicfs.BatchFile
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if _, _, err := writer.PutBatch(batch); err != nil {
			return fmt.Errorf("write immutable batch: %w", err)
		}
		batch = batch[:0]
		return nil
	}
	for _, file := range output.files {
		if err = ctx.Err(); err != nil {
			return err
		}
		if !strings.HasPrefix(file.path, "manifests/") {
			batch = append(batch, publicfs.BatchFile{Path: file.path, Bytes: file.bytes, CheckExistingBytes: true})
			continue
		}
		if err = flush(); err != nil {
			return err
		}
		if err = writer.Put(file.path, file.bytes); err != nil {
			return fmt.Errorf("write %s: %w", file.path, err)
		}
		if err = writer.Event("manifest-ready"); err != nil {
			return err
		}
	}
	if err = flush(); err != nil {
		return err
	}
	_, err = writer.ReplaceHead(output.head)
	return err
}
