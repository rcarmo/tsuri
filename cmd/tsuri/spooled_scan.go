package main

import (
	"context"

	"gitea.local/rcarmo/tsuri/build"
)

func scanSiteSpool(ctx context.Context, root string, spool *build.ChangeSpool) error {
	if err := walkSite(ctx, root, func(change build.Change) error {
		return spool.Append(ctx, change)
	}); err != nil {
		return err
	}
	return spool.Seal(ctx)
}
