package build

import (
	"context"
	"errors"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

var errDocumentRecordSpoolUnavailable = errors.New("document record spooling unavailable")

type documentRecordSpool struct{ path string }

func newDocumentRecordSpool(string) (*documentRecordSpool, error) {
	return nil, errDocumentRecordSpoolUnavailable
}
func (*documentRecordSpool) append(context.Context, format.DocRecord) error {
	return errDocumentRecordSpoolUnavailable
}
func (*documentRecordSpool) seal() error { return errDocumentRecordSpoolUnavailable }
func (*documentRecordSpool) source(context.Context) (func() (tree.Item, bool, error), func() error, error) {
	return nil, nil, errDocumentRecordSpoolUnavailable
}
func (*documentRecordSpool) close() error { return nil }
