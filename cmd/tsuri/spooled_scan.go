package main

import (
	"context"
	"errors"

	"gitea.local/rcarmo/tsuri/build"
)

func scanSiteSpool(ctx context.Context, root string, spool *build.ChangeSpool) error {
	return errors.New("spooled site scan is not implemented")
}
